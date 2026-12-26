package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ssws.dev/soft/pkg/cigrant"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db/models"
)

var (
	// ErrNoRunLog means no status of the commit has a log this server can
	// read: its link does not point at a configured runner, or the context
	// asked for does not exist.
	ErrNoRunLog = errors.New("no run log for this commit")

	// ErrAmbiguousRunLog means several statuses have a log and the caller
	// did not say which.
	ErrAmbiguousRunLog = errors.New("several statuses have a run log; name a context")

	// ErrRunLogUnavailable means the runner did not hand the log over: it
	// is unreachable, or the run has been pruned.
	ErrRunLogUnavailable = errors.New("the runner did not return the log")
)

const (
	// runLogGrantTTL is how long the grant the server mints for its own
	// fetch lasts. It only has to survive one request.
	runLogGrantTTL = time.Minute

	// maxRunLogBytes bounds what one fetch relays.
	maxRunLogBytes = 64 << 20
)

// runLogClient fetches from runners. It never follows a redirect: the
// address was checked against the configured runners, and a redirect would
// carry the request, grant included, somewhere that was not.
//
// There is no overall timeout, because an artifact is relayed at the pace
// of whoever is downloading it; the caller's context ends the fetch when
// they leave. A runner that does not answer is given up on quickly.
var runLogClient = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		MaxIdleConns:          8,
		IdleConnTimeout:       time.Minute,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// runLogURL maps a status link to the address the log is fetched from, or
// reports false when the link is not under a configured runner.
func runLogURL(runners []config.RunnerEndpoint, target string) (*url.URL, bool) {
	for _, r := range runners {
		if !cigrant.Under(target, r.Link) {
			continue
		}
		t, err := url.Parse(target)
		if err != nil {
			return nil, false
		}
		link, err := url.Parse(r.Link)
		if err != nil {
			return nil, false
		}
		fetch, err := url.Parse(r.Fetch)
		if err != nil {
			return nil, false
		}
		rest := strings.TrimPrefix(t.Path, strings.TrimSuffix(link.Path, "/"))
		fetch.Path = strings.TrimSuffix(fetch.Path, "/") + rest
		fetch.RawQuery, fetch.Fragment = "", ""
		return fetch, true
	}
	return nil, false
}

// HasRunLog reports whether this server can fetch the run log a status
// links to: grants are configured and the link is under a runner.
func (b *Backend) HasRunLog(ctx context.Context, target string) bool {
	cfg := config.FromContext(ctx).Statuses
	if cfg.GrantSecret == "" {
		return false
	}
	_, ok := runLogURL(cfg.Runners(), target)
	return ok
}

// RunStatus picks the status of a commit whose run log this server can
// read. With a context it is that status; without one it is the only
// status that links to a configured runner.
func (b *Backend) RunStatus(ctx context.Context, repoID int64, sha, statusContext string) (models.CommitStatus, error) {
	statuses, err := b.store.GetCommitStatuses(ctx, b.db, repoID, sha)
	if err != nil {
		return models.CommitStatus{}, err
	}
	runners := config.FromContext(ctx).Statuses.Runners()
	var found []models.CommitStatus
	for _, s := range statuses {
		if statusContext != "" && s.Context != statusContext {
			continue
		}
		if _, ok := runLogURL(runners, s.TargetURL); ok {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return models.CommitStatus{}, ErrNoRunLog
	case 1:
		return found[0], nil
	default:
		return models.CommitStatus{}, ErrAmbiguousRunLog
	}
}

// runFetch asks the runner behind a status link for something of that
// run's: suffix is appended to the run's address and query added to it.
//
// The caller must have checked that whoever asked may read the repository:
// the server fetches with a grant it mints for itself, so this is the only
// check there is. The link is one a writer of the repository chose, so the
// fetch goes only to a configured runner, never wherever the link points.
func (b *Backend) runFetch(ctx context.Context, repo, target, suffix string, query url.Values, header http.Header) (*http.Response, error) {
	cfg := config.FromContext(ctx).Statuses
	u, ok := runLogURL(cfg.Runners(), target)
	if !ok || cfg.GrantSecret == "" {
		return nil, ErrNoRunLog
	}
	u.Path += suffix
	if query == nil {
		query = url.Values{}
	}
	query.Set(cigrant.Param, cigrant.Mint(cfg.GrantSecret, repo, time.Now().Add(runLogGrantTTL)))
	u.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrRunLogUnavailable
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := runLogClient.Do(req)
	if err != nil {
		// The error text holds the request URL, and with it the grant.
		b.logger.Warn("runner fetch failed", "repo", repo, "runner", u.Host)
		return nil, ErrRunLogUnavailable
	}
	return resp, nil
}

// RunLog returns the log of the run a status links to, from byte offset on.
// The body is empty when the log has nothing past offset yet. See runFetch
// for what the caller must have checked.
func (b *Backend) RunLog(ctx context.Context, repo, target string, offset int64) (io.ReadCloser, error) {
	header := http.Header{}
	if offset > 0 {
		header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := b.runFetch(ctx, repo, target, "", url.Values{"raw": {"1"}}, header)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK:
		// The runner ignored the range and sent the log from the start.
		if offset > 0 {
			if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
				resp.Body.Close() //nolint:errcheck
				return io.NopCloser(strings.NewReader("")), nil
			}
		}
	case http.StatusRequestedRangeNotSatisfiable:
		resp.Body.Close() //nolint:errcheck
		return io.NopCloser(strings.NewReader("")), nil
	default:
		resp.Body.Close() //nolint:errcheck
		return nil, ErrRunLogUnavailable
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, maxRunLogBytes), resp.Body}, nil
}

// RunArtifact is one file a run's workflows uploaded.
type RunArtifact struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// artifactNameOK accepts the names a runner lists: one plain path segment.
func artifactNameOK(name string) bool {
	if name == "" || len(name) > 255 || name[0] == '.' || name[0] == '-' {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// RunArtifacts lists the artifacts of the run a status links to. See
// runFetch for what the caller must have checked.
func (b *Backend) RunArtifacts(ctx context.Context, repo, target string) ([]RunArtifact, error) {
	resp, err := b.runFetch(ctx, repo, target, "/artifacts", nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, ErrRunLogUnavailable
	}
	var body struct {
		Artifacts []RunArtifact `json:"artifacts"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, ErrRunLogUnavailable
	}
	out := make([]RunArtifact, 0, len(body.Artifacts))
	for _, a := range body.Artifacts {
		// The names come from another machine and end up in links.
		if artifactNameOK(a.Name) && a.Size >= 0 {
			out = append(out, a)
		}
	}
	return out, nil
}

// RunArtifact opens one artifact of the run a status links to, and returns
// its size, or -1 when the runner did not say. See runFetch for what the
// caller must have checked.
func (b *Backend) RunArtifact(ctx context.Context, repo, target, name string) (io.ReadCloser, int64, error) {
	if !artifactNameOK(name) {
		return nil, 0, ErrRunLogUnavailable
	}
	resp, err := b.runFetch(ctx, repo, target, "/artifacts/"+name, nil, nil)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close() //nolint:errcheck
		return nil, 0, ErrRunLogUnavailable
	}
	return resp.Body, resp.ContentLength, nil
}
