package runner

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

// TriggerSecretHeader carries the shared secret on POST /trigger.
const TriggerSecretHeader = "X-Runner-Secret"

// Server exposes the two trigger paths over HTTP:
//
//	POST /trigger  {repo, ref, sha} — shared-secret header, for post-receive hooks
//	POST /webhook  Soft Serve push payload — X-SoftServe-Signature HMAC
//	GET  /healthz
type Server struct {
	Runner *Runner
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
