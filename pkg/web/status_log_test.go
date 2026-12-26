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

// statusLog asks the API for a commit's run log.
func (f *sameAnswerFixture) statusLog(t *testing.T, caller, repo, query string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/api/v1/repos/"+repo+"/statuses/"+grantSHA+"/log"+query, nil)
	if auth := f.callers[caller](repo); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

// The log endpoint hands a run's log to a caller who may read the
// repository, fetching it from the runner with a grant of its own, and
// never asks the runner on behalf of anyone else.
func TestStatusLogEndpoint(t *testing.T) {
	const fullLog = "line one\nline two\n<script>alert(1)</script>\n"
	var asked []string
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		repo := strings.ReplaceAll(strings.Split(strings.TrimPrefix(r.URL.Path, "/runs/"), "/")[0], "__", "/")
		if _, ok := cigrant.Verify("shared", repo, r.URL.Query().Get(cigrant.Param), time.Now()); !ok ||
			(r.URL.Query().Get("raw") == "" && !strings.Contains(r.URL.Path, "/artifacts")) || strings.HasSuffix(r.URL.Path, "/gone") {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/artifacts") {
			fmt.Fprint(w, `{"artifacts":[{"name":"report.zip","size":9},{"name":"../evil","size":1},{"name":"x y","size":1}]}`) //nolint:errcheck
			return
		}
		if strings.HasSuffix(r.URL.Path, "/artifacts/report.zip") {
			fmt.Fprint(w, "<html>zip") //nolint:errcheck
			return
		}
		if strings.Contains(r.URL.Path, "/artifacts/") {
			http.NotFound(w, r)
			return
		}
		// Like http.ServeFile, honour a range.
		var from int
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); err == nil {
			if from >= len(fullLog) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.WriteHeader(http.StatusPartialContent)
		}
		fmt.Fprint(w, fullLog[from:]) //nolint:errcheck
	}))
	defer runner.Close()

	f := newSameAnswerFixture(t)
	cfg := config.FromContext(f.ctx)
	cfg.Statuses.RunnerURL = "https://ci.test=" + runner.URL
	cfg.Statuses.GrantSecret = "shared"
	owner, err := f.be.User(f.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	set := func(repo, statusContext, state, link string) {
		t.Helper()
		rp, err := f.be.Repository(f.ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.FromContext(f.ctx).SetCommitStatus(f.ctx, db.FromContext(f.ctx),
			rp.ID(), grantSHA, statusContext, state, "", link, owner.ID()); err != nil {
			t.Fatal(err)
		}
	}
	set(hiddenName, "ci", "pending", "https://ci.test/runs/team__secret/1")
	set(hiddenName, "elsewhere", "success", "https://elsewhere.test/builds/7")

	// The owner gets the log, as plain text that a browser will not run.
	w := f.statusLog(t, "owner-token", hiddenName, "")
	if w.Code != http.StatusOK || w.Body.String() != fullLog {
		t.Fatalf("owner: %d %q", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("log served as %q, nosniff %q", ct, w.Header().Get("X-Content-Type-Options"))
	}
	if got := w.Header().Get("X-Status-State"); got != "pending" {
		t.Fatalf("X-Status-State = %q", got)
	}

	// Polling: from an offset, then nothing new, then the run finishes.
	if w := f.statusLog(t, "owner-token", hiddenName, "?offset=9"); w.Code != http.StatusOK || w.Body.String() != fullLog[9:] {
		t.Fatalf("offset 9: %d %q", w.Code, w.Body.String())
	}
	set(hiddenName, "ci", "success", "https://ci.test/runs/team__secret/1")
	w = f.statusLog(t, "owner-token", hiddenName, fmt.Sprintf("?offset=%d", len(fullLog)))
	if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("X-Status-State") != "success" {
		t.Fatalf("at the end: %d %q state %q", w.Code, w.Body.String(), w.Header().Get("X-Status-State"))
	}
	for _, bad := range []string{"?offset=-1", "?offset=x"} {
		if w := f.statusLog(t, "owner-token", hiddenName, bad); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, w.Code)
		}
	}

	// The grouped view: the same log as JSON, text kept as text, and the
	// statuses list saying which status has a log to ask for.
	w = f.statusLog(t, "owner-token", hiddenName, "?format=steps")
	var steps struct {
		Context   string `json:"context"`
		State     string `json:"state"`
		Truncated bool   `json:"truncated"`
		Log       struct {
			Preamble [][]struct {
				T string `json:"t"`
			} `json:"preamble"`
		} `json:"log"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &steps); err != nil || w.Code != http.StatusOK {
		t.Fatalf("steps view: %d %v %s", w.Code, err, w.Body.String())
	}
	if steps.Context != "ci" || steps.State != "success" || steps.Truncated ||
		len(steps.Log.Preamble) != 3 || steps.Log.Preamble[2][0].T != "<script>alert(1)</script>" {
		t.Fatalf("steps view = %+v", steps)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("steps view served as %q", ct)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/api/v1/repos/"+hiddenName+"/statuses?sha="+grantSHA, nil)
	req.Header.Set("Authorization", f.callers["owner-token"](hiddenName))
	lw := httptest.NewRecorder()
	f.handler.ServeHTTP(lw, req)
	var list struct {
		Statuses []struct {
			Context string `json:"context"`
			HasLog  bool   `json:"hasLog"`
		} `json:"statuses"`
	}
	if err := json.Unmarshal(lw.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, s := range list.Statuses {
		if s.HasLog != (s.Context == "ci") {
			t.Fatalf("status %q: hasLog = %v", s.Context, s.HasLog)
		}
	}

	// Artifacts: the runner's list, minus names that are not one plain
	// path segment, and each file as a download that a browser will not
	// render.
	get := func(caller, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
			"/api/v1/repos/"+hiddenName+"/statuses/"+grantSHA+path, nil)
		if auth := f.callers[caller](hiddenName); auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		return rec
	}
	if w := get("owner-token", "/artifacts"); w.Code != http.StatusOK ||
		strings.TrimSpace(w.Body.String()) != `{"artifacts":[{"name":"report.zip","size":9}],"context":"ci"}` {
		t.Fatalf("artifact list: %d %s", w.Code, w.Body.String())
	}
	w = get("owner-token", "/artifacts/report.zip")
	if w.Code != http.StatusOK || w.Body.String() != "<html>zip" ||
		w.Header().Get("Content-Type") != "application/octet-stream" ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		w.Header().Get("Content-Disposition") != `attachment; filename="report.zip"` {
		t.Fatalf("artifact download: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	for _, bad := range []string{"/artifacts/missing.zip", "/artifacts/..%2Fevil", "/artifacts/.hidden"} {
		if w := get("owner-token", bad); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "zip") {
			t.Fatalf("%s: %d %q", bad, w.Code, w.Body.String())
		}
	}
	asked = nil
	for _, caller := range []string{"anonymous", "stranger-token", "bad-token"} {
		for _, path := range []string{"/artifacts", "/artifacts/report.zip"} {
			if w := get(caller, path); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "zip") {
				t.Fatalf("%s %s: %d %q", caller, path, w.Code, w.Body.String())
			}
		}
	}
	if len(asked) != 0 {
		t.Fatalf("the runner was asked for artifacts on behalf of callers without access: %v", asked)
	}

	// Statuses with no log here, and a run the runner no longer has.
	for _, q := range []string{"?context=elsewhere", "?context=nope"} {
		if w := f.statusLog(t, "owner-token", hiddenName, q); w.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
		}
	}
	set(hiddenName, "second", "success", "https://ci.test/runs/team__secret/gone")
	if w := f.statusLog(t, "owner-token", hiddenName, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("two logs, no context: %d", w.Code)
	}
	if w := f.statusLog(t, "owner-token", hiddenName, "?context=second"); w.Code != http.StatusBadGateway {
		t.Fatalf("pruned run: %d", w.Code)
	}
	if w := f.statusLog(t, "owner-token", hiddenName, "?context=ci"); w.Code != http.StatusOK {
		t.Fatalf("named context: %d", w.Code)
	}

	// Nobody else gets a byte of it, and the runner is never asked for them.
	asked = nil
	for _, caller := range []string{"anonymous", "stranger-token", "bad-token"} {
		w := f.statusLog(t, caller, hiddenName, "?context=ci")
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "line one") {
			t.Fatalf("%s: %d %q", caller, w.Code, w.Body.String())
		}
	}
	if len(asked) != 0 {
		t.Fatalf("the runner was asked for callers without access: %v", asked)
	}

	// With grants off there is no log to relay.
	cfg.Statuses.RunnerURL, cfg.Statuses.GrantSecret = "", ""
	if w := f.statusLog(t, "owner-token", hiddenName, "?context=ci"); w.Code != http.StatusNotFound {
		t.Fatalf("grants off: %d", w.Code)
	}
}
