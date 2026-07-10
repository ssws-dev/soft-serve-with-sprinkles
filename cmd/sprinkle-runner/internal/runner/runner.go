// Package runner is the core of sprinkle-runner: a bounded work queue that
// executes CI jobs for pushed commits and persists their logs and results.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Job is one push to build: a repo at a specific SHA.
type Job struct {
	Repo string `json:"repo"`
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
}

// EventPayload renders the synthetic GitHub push event handed to act, so
// github.ref / github.sha are faithful inside the job. Tag refs stay push
// events — the payload's ref carries the tag.
func (j Job) EventPayload() ([]byte, error) {
	return json.Marshal(map[string]any{
		"ref":   j.Ref,
		"after": j.SHA,
		"repository": map[string]any{
			"full_name": j.Repo,
		},
	})
}

var (
	repoRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*(/[a-zA-Z0-9._-]+)*$`)
	shaRe  = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

// Validate rejects jobs whose fields could escape the run directory or the
// clone-URL template.
func (j Job) Validate() error {
	if !repoRe.MatchString(j.Repo) || strings.Contains(j.Repo, "..") {
		return fmt.Errorf("invalid repo name %q", j.Repo)
	}
	if !shaRe.MatchString(j.SHA) {
		return fmt.Errorf("invalid sha %q", j.SHA)
	}
	if strings.Trim(j.SHA, "0") == "" {
		return fmt.Errorf("zero sha (ref deletion)")
	}
	if !strings.HasPrefix(j.Ref, "refs/") {
		return fmt.Errorf("invalid ref %q", j.Ref)
	}
	return nil
}

// Executor runs one job, streaming combined output to logw. It returns the
// job's exit code; err is reserved for failures to run at all (clone errors,
// missing binaries), not failing workflows.
type Executor interface {
	Execute(ctx context.Context, job Job, logw io.Writer) (exitCode int, err error)
}

// Reporter receives run state transitions (pending, then one of
// success/failure/error). The statuses-API reporter lands in a follow-up;
// NopReporter keeps the seam open until then.
type Reporter interface {
	Report(ctx context.Context, job Job, state, description string)
}

// NopReporter discards all reports.
type NopReporter struct{}

// Report implements Reporter.
func (NopReporter) Report(context.Context, Job, string, string) {}

// Result is the persisted outcome of one run (result.json in the run dir).
type Result struct {
	Job
	State      string    `json:"state"` // success | failure | error
	ExitCode   int       `json:"exit_code"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
}

// Config tunes the runner.
type Config struct {
	Workdir     string   // run dirs live under Workdir/runs
	Concurrency int      // parallel workers (default 2)
	QueueSize   int      // pending-job bound (default 64)
	KeepRuns    int      // retained run dirs per repo (default 20)
	Allowlist   []string // repos allowed to build; empty allows all
}

// ErrQueueFull is returned by Enqueue when the pending-job bound is hit.
var ErrQueueFull = errors.New("job queue is full")

// ErrClosed is returned by Enqueue after Close.
var ErrClosed = errors.New("runner is shut down")

// Runner owns the queue, the workers, and run-dir persistence.
type Runner struct {
	cfg      Config
	exec     Executor
	reporter Reporter
	logger   *slog.Logger

	jobs   chan Job
	wg     sync.WaitGroup
	mu     sync.Mutex
	closed bool
	seq    int
}

// New builds a Runner; zero config fields get defaults.
func New(cfg Config, exec Executor, reporter Reporter, logger *slog.Logger) *Runner {
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 2
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 64
	}
	if cfg.KeepRuns <= 0 {
		cfg.KeepRuns = 20
	}
	if reporter == nil {
		reporter = NopReporter{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{
		cfg:      cfg,
		exec:     exec,
		reporter: reporter,
		logger:   logger,
		jobs:     make(chan Job, cfg.QueueSize),
	}
}

// Allowed reports whether the repo may be built under the allowlist.
func (r *Runner) Allowed(repo string) bool {
	if len(r.cfg.Allowlist) == 0 {
		return true
	}
	for _, a := range r.cfg.Allowlist {
		if a == repo {
			return true
		}
	}
	return false
}

// Start launches the worker pool. Workers drain the queue until Close, then
// exit; ctx cancels the job in flight.
func (r *Runner) Start(ctx context.Context) {
	for i := 0; i < r.cfg.Concurrency; i++ {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			for job := range r.jobs {
				r.runOne(ctx, job)
			}
		}()
	}
}

// Enqueue adds a job to the queue without blocking.
func (r *Runner) Enqueue(job Job) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	select {
	case r.jobs <- job:
		return nil
	default:
		return ErrQueueFull
	}
}

// Close stops intake and waits for in-flight and queued jobs to finish.
func (r *Runner) Close() {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.jobs)
	}
	r.mu.Unlock()
	r.wg.Wait()
}

// repoDir flattens a repo name into one path segment (validated by Job, so
// no traversal is possible).
func repoDir(repo string) string {
	return strings.ReplaceAll(repo, "/", "__")
}

func (r *Runner) runOne(ctx context.Context, job Job) {
	r.mu.Lock()
	r.seq++
	seq := r.seq
	r.mu.Unlock()

	started := time.Now()
	dir := filepath.Join(r.cfg.Workdir, "runs", repoDir(job.Repo),
		fmt.Sprintf("%s-%s-%04d", started.UTC().Format("20060102-150405"), job.SHA[:8], seq))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.logger.Error("create run dir", "dir", dir, "err", err)
		return
	}
	logf, err := os.Create(filepath.Join(dir, "log.txt"))
	if err != nil {
		r.logger.Error("create run log", "dir", dir, "err", err)
		return
	}
	defer logf.Close() //nolint:errcheck

	r.logger.Info("run started", "repo", job.Repo, "ref", job.Ref, "sha", job.SHA[:8], "dir", dir)
	r.reporter.Report(ctx, job, "pending", "act: workflows running")

	code, execErr := r.exec.Execute(ctx, job, logf)
	res := Result{
		Job:        job,
		ExitCode:   code,
		StartedAt:  started,
		FinishedAt: time.Now(),
	}
	switch {
	case execErr != nil:
		res.State = "error"
		res.Error = execErr.Error()
		fmt.Fprintf(logf, "\nsprinkle-runner: run error: %v\n", execErr)
	case code != 0:
		res.State = "failure"
	default:
		res.State = "success"
	}

	if data, err := json.MarshalIndent(res, "", "  "); err == nil {
		if err := os.WriteFile(filepath.Join(dir, "result.json"), data, 0o644); err != nil {
			r.logger.Error("write result", "dir", dir, "err", err)
		}
	}

	desc := map[string]string{
		"success": "act: workflows passed",
		"failure": "act: workflows failed",
		"error":   "act: run error",
	}[res.State]
	r.reporter.Report(ctx, job, res.State, desc)
	r.logger.Info("run finished", "repo", job.Repo, "sha", job.SHA[:8],
		"state", res.State, "exit", code, "took", res.FinishedAt.Sub(started).Round(time.Millisecond))

	if err := r.prune(job.Repo); err != nil {
		r.logger.Error("prune runs", "repo", job.Repo, "err", err)
	}
}

// prune keeps the newest KeepRuns run dirs for a repo and removes the rest.
// Run dir names sort chronologically (UTC timestamp + sequence).
func (r *Runner) prune(repo string) error {
	base := filepath.Join(r.cfg.Workdir, "runs", repoDir(repo))
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	if len(names) <= r.cfg.KeepRuns {
		return nil
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	var firstErr error
	for _, name := range names[r.cfg.KeepRuns:] {
		if err := os.RemoveAll(filepath.Join(base, name)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
