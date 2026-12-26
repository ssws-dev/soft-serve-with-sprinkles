package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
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
var runLogClient = &http.Client{
	Timeout: 60 * time.Second,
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

// RunLog returns the log of the run a status links to, from byte offset on.
// The body is empty when the log has nothing past offset yet.
//
// The caller must have checked that whoever asked may read the repository:
// the server fetches with a grant it mints for itself, so this is the only
// check there is. The link is one a writer of the repository chose, so the
// fetch goes only to a configured runner, never wherever the link points.
func (b *Backend) RunLog(ctx context.Context, repo, target string, offset int64) (io.ReadCloser, error) {
	cfg := config.FromContext(ctx).Statuses
	u, ok := runLogURL(cfg.Runners(), target)
	if !ok || cfg.GrantSecret == "" {
		return nil, ErrNoRunLog
	}
	q := url.Values{}
	q.Set("raw", "1")
	q.Set(cigrant.Param, cigrant.Mint(cfg.GrantSecret, repo, time.Now().Add(runLogGrantTTL)))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrRunLogUnavailable
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := runLogClient.Do(req)
	if err != nil {
		// The error text holds the request URL, and with it the grant.
		b.logger.Warn("run log fetch failed", "repo", repo, "runner", u.Host)
		return nil, ErrRunLogUnavailable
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
