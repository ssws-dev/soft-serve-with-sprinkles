package runner

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"ssws.dev/soft/pkg/actlog"
)

// TriggerSecretHeader carries the shared secret on POST /trigger.
const TriggerSecretHeader = "X-Runner-Secret"

// Server exposes the trigger paths and run-log pages over HTTP:
//
//	POST /trigger          {repo, ref, sha} — shared-secret header, for post-receive hooks
//	POST /webhook          Soft Serve push payload — X-SoftServe-Signature HMAC
//	GET  /runs             recent runs (HTML)
//	GET  /runs/{repo}/{run} one run's log (HTML; ?raw=1 for text/plain)
//	GET  /runs/{repo}/{run}/artifacts/{name} one uploaded artifact (download)
//	GET  /preview/{repo}/{run}/{grant}/…     the run's "preview" artifact, served as a site (preview.go)
//	GET  /healthz
//
// The /runs pages show a run only to a visitor who may read its repository
// on the forge (see Access). Everyone else gets the answer an unknown run
// gets, and /runs lists only what the visitor may see.
type Server struct {
	Runner *Runner
	// Access decides who sees which runs. Nil shows nothing.
	Access *Access
	// TriggerSecret guards /trigger; empty disables the path.
	TriggerSecret string
	// WebhookSecret verifies X-SoftServe-Signature; empty disables /webhook.
	WebhookSecret string
	Logger        *slog.Logger
}

// Handler returns the routed HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /trigger", s.handleTrigger)
	mux.HandleFunc("POST /webhook", s.handleWebhook)
	mux.HandleFunc("GET /runs", s.handleRunList)
	mux.HandleFunc("GET /runs/{repo}/{run}", s.handleRunLog)
	mux.HandleFunc("GET /runs/{repo}/{run}/artifacts", s.handleArtifactList)
	mux.HandleFunc("GET /runs/{repo}/{run}/artifacts/{name}", s.handleArtifact)
	mux.HandleFunc("GET /preview/{repo}/{run}/{grant}", s.handlePreviewRoot)
	mux.HandleFunc("GET /preview/{repo}/{run}/{grant}/{path...}", s.handlePreview)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, "ok\n") //nolint:errcheck
	})
	return mux
}

func (s *Server) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

// enqueue runs the shared tail of both trigger paths: validate, allowlist,
// queue. webhookStyle softens rejections to 2xx so Soft Serve's delivery log
// stays green for deliveries we deliberately ignore.
func (s *Server) enqueue(w http.ResponseWriter, job Job, webhookStyle bool) {
	if err := job.Validate(); err != nil {
		if webhookStyle && strings.Contains(err.Error(), "zero sha") {
			writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "ref deletion"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !s.Runner.Allowed(job.Repo) {
		if webhookStyle {
			writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "repo not allowlisted"})
			return
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "repo not allowlisted"})
		return
	}
	if err := s.Runner.Enqueue(job); err != nil {
		code := http.StatusServiceUnavailable
		if errors.Is(err, ErrQueueFull) {
			code = http.StatusTooManyRequests
		}
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	s.logger().Info("job queued", "repo", job.Repo, "ref", job.Ref, "sha", job.SHA[:8])
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (s *Server) handleTrigger(w http.ResponseWriter, r *http.Request) {
	if s.TriggerSecret == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "trigger path not configured"})
		return
	}
	got := r.Header.Get(TriggerSecretHeader)
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.TriggerSecret)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "bad secret"})
		return
	}

	var job Job
	body := http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(body).Decode(&job); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	s.enqueue(w, job, false)
}

// runFor resolves the run a request names and checks the visitor may see
// it. A run that does not exist and a run the visitor may not see get the
// same 404. done means a response has already been written.
func (s *Server) runFor(w http.ResponseWriter, r *http.Request, redirect bool) (runID string, done bool) {
	runID = r.PathValue("repo") + "/" + r.PathValue("run")
	scope, ok := s.Runner.RunScope(runID)
	if !ok {
		http.NotFound(w, r)
		return "", true
	}
	ok, done = s.Access.Admit(w, r, scope, redirect)
	if !ok {
		http.NotFound(w, r)
		return "", true
	}
	return runID, done
}

func (s *Server) handleRunList(w http.ResponseWriter, r *http.Request) {
	// Filter before truncating, so runs the visitor may not see cannot push
	// the ones they may off the page.
	var runs []RunInfo
	allowed := map[string]bool{}
	for _, run := range s.Runner.ListRuns(0) {
		// A run of a change in progress is listed only for those who may
		// see the repository's work in progress.
		scope := run.Scope()
		ok, seen := allowed[scope]
		if !seen {
			ok = s.Access.Allowed(r, scope)
			allowed[scope] = ok
		}
		if ok {
			runs = append(runs, run)
		}
		if len(runs) == 100 {
			break
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<!doctype html><title>sprinkle-runner</title>` +
		`<style>body{font:14px/1.5 monospace;margin:2rem;background:#111;color:#ddd}` +
		`a{color:#8cf}th{text-align:left;padding-right:1.5rem}td{padding-right:1.5rem}` +
		`.success{color:#5f5}.failure{color:#f55}.error{color:#fa0}</style>` +
		`<h1>sprinkle-runner</h1>`)
	if len(runs) == 0 {
		b.WriteString(`<p>no runs yet</p>`)
	} else {
		b.WriteString(`<table><tr><th>when</th><th>repo</th><th>ref</th><th>sha</th><th>state</th><th>took</th></tr>`)
		for _, run := range runs {
			took := run.FinishedAt.Sub(run.StartedAt).Round(10 * time.Millisecond)
			fmt.Fprintf(&b,
				`<tr><td>%s</td><td>%s</td><td>%s</td><td><a href="/runs/%s">%s</a></td><td class=%q>%s</td><td>%s</td></tr>`,
				html.EscapeString(run.StartedAt.Format("2006-01-02 15:04:05")),
				html.EscapeString(run.Repo),
				html.EscapeString(strings.TrimPrefix(run.Ref, "refs/heads/")),
				html.EscapeString(run.ID),
				run.SHA[:8],
				run.State, run.State, took)
		}
		b.WriteString(`</table>`)
	}
	io.WriteString(w, b.String()) //nolint:errcheck
}

// handleRunLog serves one run three ways: ?raw=1 streams the plain log.txt
// (the "view raw" link and any tooling), ?partial=1 returns just the rendered
// log body for the in-flight poll, and otherwise the full themed page.
func (s *Server) handleRunLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// Only the full page redirects a grant away; raw and partial fetches
	// are made by tools and scripts and are answered in place.
	runID, done := s.runFor(w, r, q.Get("raw") == "" && q.Get("partial") == "")
	if done {
		return
	}
	path, ok := s.Runner.LogPath(runID)
	if !ok {
		http.NotFound(w, r)
		return
	}

	if r.URL.Query().Get("raw") != "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		http.ServeFile(w, r, path)
		return
	}

	data, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "read log", http.StatusInternalServerError)
		return
	}
	rl := actlog.Parse(bytes.NewReader(data))
	res, done := s.Runner.RunResult(runID)
	pd := buildPageData(runID, res, done)
	pd.Artifacts = s.Runner.ListArtifacts(runID)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Run-State", pd.State)
	if r.URL.Query().Get("partial") != "" {
		renderLogBody(w, pd, rl)
		return
	}
	renderRunPage(w, pd, rl)
}

// handleArtifactList lists a run's artifacts as JSON, for the forge, which
// shows them on its own pages and relays the downloads.
func (s *Server) handleArtifactList(w http.ResponseWriter, r *http.Request) {
	runID, done := s.runFor(w, r, false)
	if done {
		return
	}
	type item struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	out := []item{}
	for _, a := range s.Runner.ListArtifacts(runID) {
		out = append(out, item{Name: a.Name, Size: a.Size})
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": out})
}

// handleArtifact serves one artifact as a download. Artifacts are whatever a
// workflow chose to upload, so they are never rendered inline: attachment
// disposition plus nosniff keeps an uploaded HTML file from running in this
// origin.
func (s *Server) handleArtifact(w http.ResponseWriter, r *http.Request) {
	runID, done := s.runFor(w, r, false)
	if done {
		return
	}
	name := r.PathValue("name")
	path, ok := s.Runner.ArtifactPath(runID, name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	http.ServeFile(w, r, path)
}

func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if s.WebhookSecret == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "webhook path not configured"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read body"})
		return
	}

	// Signature is HMAC-SHA256 over the raw bytes as delivered (ci.md).
	mac := hmac.New(sha256.New, []byte(s.WebhookSecret))
	mac.Write(body) //nolint:errcheck
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-SoftServe-Signature"))) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "bad signature"})
		return
	}

	if ev := r.Header.Get("X-SoftServe-Event"); ev != "push" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored", "reason": "event " + ev})
		return
	}

	var payload struct {
		Ref        string `json:"ref"`
		After      string `json:"after"`
		Repository struct {
			Name string `json:"name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON payload"})
		return
	}
	s.enqueue(w, Job{Repo: payload.Repository.Name, Ref: payload.Ref, SHA: payload.After}, true)
}
