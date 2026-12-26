package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ssws.dev/soft/pkg/cigrant"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/store"
)

// The log relay works for any service listed in statuses.runner_url, not only
// sprinkle-runner: here a deploy service with its own address, its own status
// context and a log that is not act output. It ignores byte ranges and has no
// artifacts, and it verifies the grant as ci.md asks a log source to.
func TestLogFromAnotherService(t *testing.T) {
	const deployLog = "[12:00:01] building release\n\x1b[32m[12:03:44] deployed\x1b[0m\n"
	logs := map[string]string{"/runs/42": hiddenName}
	deployer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repo, ok := logs[r.URL.Path]
		if !ok {
			http.NotFound(w, r) // includes /runs/42/artifacts
			return
		}
		if _, ok := cigrant.Verify("shared", repo, r.URL.Query().Get(cigrant.Param), time.Now()); !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, deployLog) //nolint:errcheck
	}))
	defer deployer.Close()
	runner := httptest.NewServer(http.NotFoundHandler())
	defer runner.Close()

	f := newSameAnswerFixture(t)
	cfg := config.FromContext(f.ctx)
	cfg.Statuses.RunnerURL = "https://ci.test=" + runner.URL + ", https://deploy.test=" + deployer.URL
	cfg.Statuses.GrantSecret = "shared"
	owner, err := f.be.User(f.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	set := func(repo, statusContext, link string) {
		t.Helper()
		rp, err := f.be.Repository(f.ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.FromContext(f.ctx).SetCommitStatus(f.ctx, db.FromContext(f.ctx),
			rp.ID(), grantSHA, statusContext, "success", "deployed", link, owner.ID()); err != nil {
			t.Fatal(err)
		}
	}
	set(hiddenName, "deploy", "https://deploy.test/runs/42")

	// The plain log, whole and from an offset the service itself ignores.
	if w := f.statusLog(t, "owner-token", hiddenName, "?context=deploy"); w.Code != http.StatusOK || w.Body.String() != deployLog {
		t.Fatalf("log: %d %q", w.Code, w.Body.String())
	}
	if w := f.statusLog(t, "owner-token", hiddenName, "?context=deploy&offset=28"); w.Code != http.StatusOK || w.Body.String() != deployLog[28:] {
		t.Fatalf("offset: %d %q", w.Code, w.Body.String())
	}

	// Grouped for the web UI: no jobs, every line kept, colour included.
	w := f.statusLog(t, "owner-token", hiddenName, "?context=deploy&format=steps")
	var steps struct {
		Context string `json:"context"`
		Log     struct {
			Preamble [][]struct {
				T  string `json:"t"`
				FG *int   `json:"fg"`
			} `json:"preamble"`
			Jobs []json.RawMessage `json:"jobs"`
		} `json:"log"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &steps); err != nil || w.Code != http.StatusOK {
		t.Fatalf("steps: %d %v %s", w.Code, err, w.Body.String())
	}
	if steps.Context != "deploy" || len(steps.Log.Jobs) != 0 || len(steps.Log.Preamble) != 2 {
		t.Fatalf("steps = %s", w.Body.String())
	}
	if last := steps.Log.Preamble[1]; len(last) != 1 || last[0].T != "[12:03:44] deployed" || last[0].FG == nil {
		t.Fatalf("second line = %+v", last)
	}

	// A service with no artifacts: no list, and nothing of the log leaks
	// into the answer.
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/api/v1/repos/"+hiddenName+"/statuses/"+grantSHA+"/artifacts?context=deploy", nil)
	req.Header.Set("Authorization", f.callers["owner-token"](hiddenName))
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "deployed") {
		t.Fatalf("artifacts: %d %s", rec.Code, rec.Body.String())
	}

	// A status on another repository that points at this log gets nothing:
	// the grant the forge sends names the repository the status is on, and
	// the service refuses it for a log of a different one.
	const otherRepo = "other/public"
	set(otherRepo, "deploy", "https://deploy.test/runs/42")
	if w := f.statusLog(t, "owner-token", otherRepo, "?context=deploy"); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "deployed") {
		t.Fatalf("log of %s read through a status on %s: %d %q", hiddenName, otherRepo, w.Code, w.Body.String())
	}
}
