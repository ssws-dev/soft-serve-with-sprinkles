package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// StatusContext is the commit-status context sprinkle-runner reports under.
const StatusContext = "sprinkle-runner"

// StatusReporter posts run states to Soft Serve's commit-statuses API
// (POST /api/v1/repos/{repo}/statuses/{sha}). Reporting is best-effort by
// contract: failures are logged and never fail the run.
type StatusReporter struct {
	// APIURL is the Soft Serve base URL, e.g. "http://localhost:23232".
	APIURL string
	// Token is an access token with write access to the repos being built.
	Token string
	// PublicURL, when set, is the runner's own externally reachable base URL;
	// statuses then carry target_url = PublicURL/runs/{runID}.
	PublicURL string
	Client    *http.Client
	Logger    *slog.Logger
	// HasPreview, when set, says whether a run uploaded a preview. The
	// report of a change in progress then names where it is served, for the
	// jj companion to hand out with a grant.
	HasPreview func(runID string) bool
}

// Report implements Reporter.
func (s *StatusReporter) Report(ctx context.Context, job Job, runID, state, description string) {
	logger := s.Logger
	if logger == nil {
		logger = slog.Default()
	}

	payload := map[string]string{
		"state":       state,
		"context":     StatusContext,
		"description": description,
	}
	if s.PublicURL != "" {
		payload["target_url"] = strings.TrimRight(s.PublicURL, "/") + "/runs/" + runID
	}
	body, err := json.Marshal(payload)
	if err != nil {
		logger.Error("status report: marshal", "err", err)
		return
	}

	url := fmt.Sprintf("%s/api/v1/repos/%s/statuses/%s",
		strings.TrimRight(s.APIURL, "/"), job.Repo, job.SHA)
	if job.Source == SourceJJ {
		// The forge keeps no status for a commit it does not have: the jj
		// companion, reached through the forge, keeps this one.
		url = fmt.Sprintf("%s/jj/v1/repos/%s/wip/%s/status",
			strings.TrimRight(s.APIURL, "/"), job.Repo, job.SHA)
		if s.PublicURL != "" && s.HasPreview != nil && state != "pending" && s.HasPreview(runID) {
			payload["preview_url"] = strings.TrimRight(s.PublicURL, "/") + "/preview/" + runID
			body, _ = json.Marshal(payload)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		logger.Error("status report: build request", "err", err)
		return
	}
	req.Header.Set("Authorization", "token "+s.Token)
	req.Header.Set("Content-Type", "application/json")

	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		logger.Error("status report failed", "repo", job.Repo, "sha", job.SHA[:8], "state", state, "err", err)
		return
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		logger.Error("status report rejected", "repo", job.Repo, "sha", job.SHA[:8],
			"state", state, "code", resp.StatusCode, "body", strings.TrimSpace(string(msg)))
	}
}

// StillPending implements RunChecker: it reports whether the forge's
// current status for the job's commit is this run, still pending. Any
// doubt (the forge cannot be asked, another run has reported since) is
// false, so that recovery leaves the status alone.
func (s *StatusReporter) StillPending(ctx context.Context, job Job, runID string) bool {
	if job.Source == SourceJJ {
		// The companion has nothing to ask: it lets a run that stays
		// pending be asked for again after a while.
		return false
	}
	url := fmt.Sprintf("%s/api/v1/repos/%s/statuses?sha=%s",
		strings.TrimRight(s.APIURL, "/"), job.Repo, job.SHA)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "token "+s.Token)
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var body struct {
		Statuses []struct {
			Context   string `json:"context"`
			State     string `json:"state"`
			TargetURL string `json:"targetUrl"`
		} `json:"statuses"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return false
	}
	for _, st := range body.Statuses {
		if st.Context != StatusContext {
			continue
		}
		// The link may carry a grant after the run ID.
		link, _, _ := strings.Cut(st.TargetURL, "?")
		return st.State == "pending" && (s.PublicURL == "" || strings.HasSuffix(link, "/runs/"+runID))
	}
	return false
}
