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

	"ssws.dev/soft/pkg/cigrant"
)

// Job is one push to build: a repo at a specific SHA.
type Job struct {
	Repo string `json:"repo"`
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	// Source says where the commit comes from. Empty is the forge's
	// repository. "jj" is a change in progress that is on no branch: the
	// forge does not have it, so it is fetched from the jj companion as a
	// bundle and its status is reported there (see docs/jj.md).
	Source string `json:"source,omitempty"`
}

// SourceJJ is the Job.Source of a change in progress in Jujutsu.
const SourceJJ = "jj"

// Scope is the name a visitor needs access to in order to see the job's
// run: the repository, or for a change in progress the repository's
// work-in-progress scope, which a reader of the repository does not have.
func (j Job) Scope() string {
	if j.Source == SourceJJ {
		return cigrant.WipScope(j.Repo)
	}
	return j.Repo
}

// EventPayload renders the synthetic GitHub push event handed to act, so
// github.ref / github.sha are faithful inside the job. Tag refs stay push
// events — the payload's ref carries the tag.
//
// The "act" marker lets a workflow skip jobs that only make sense on real
// GitHub — goreleaser snapshots, codecov uploads, workflows reused from
// another repo — with `if: ${{ !github.event.act }}`. A job-level `if` cannot
// read the `env` context, so act's own ACT=true environment variable is not
// usable there; only the event payload is in scope, and this runner owns it.
// On GitHub the key is simply absent, so the guard evaluates true and the job
// runs as normal.
func (j Job) EventPayload() ([]byte, error) {
	return json.Marshal(map[string]any{
		"ref":   j.Ref,
		"after": j.SHA,
		"act":   true,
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
	if j.Source != "" && j.Source != SourceJJ {
		return fmt.Errorf("invalid source %q", j.Source)
	}
	return nil
}

// Executor runs one job, streaming combined output to logw. It returns the
// job's exit code; err is reserved for failures to run at all (clone errors,
// missing binaries), not failing workflows.
type Executor interface {
	Execute(ctx context.Context, job Job, env RunEnv, logw io.Writer) (exitCode int, err error)
}

// RunEnv is what the Runner hands an Executor about the run it is part of,
// beyond the job itself.
type RunEnv struct {
	// ArtifactDir, when non-empty, is an existing directory inside the run
	// dir where the executor should store whatever the workflows upload with
	// actions/upload-artifact. Empty means artifacts are disabled.
	ArtifactDir string
}

// Reporter receives run state transitions (pending, then one of
// success/failure/error). runID identifies the run's page under /runs/.
type Reporter interface {
	Report(ctx context.Context, job Job, runID, state, description string)
}

// RunChecker is an optional part of a Reporter: it says whether the forge
// still shows a run as pending. Recovery asks before reporting an abandoned
// run as failed, so that it never overwrites the result of a later run of
// the same commit.
type RunChecker interface {
	StillPending(ctx context.Context, job Job, runID string) bool
}

// NopReporter discards all reports.
type NopReporter struct{}

// Report implements Reporter.
func (NopReporter) Report(context.Context, Job, string, string, string) {}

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
	Concurrency int      // parallel workers across repos (default 2); one repo never runs twice at once
	QueueSize   int      // pending-job bound (default 64)
	KeepRuns    int      // retained run dirs per repo (default 20)
	Artifacts   bool     // keep workflow artifacts in the run dir and serve them from the run page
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
	// active holds one entry per repo with a run in flight; the slice is the
	// jobs for that repo that arrived meanwhile. act names its containers
	// from the workflow and job, so two runs of one repo would collide —
	// a worker that draws a busy repo parks the job here and moves on, and
	// the worker owning the repo drains it, so a burst for one repo (a tag
	// mirror push) never stalls the other workers.
	active map[string][]Job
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
		active:   map[string][]Job{},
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
				if ctx.Err() != nil {
					// Shutting down: a run started now would be killed at
					// once. Nothing has been reported for this job yet.
					r.logger.Warn("dropping queued job: runner is stopping",
						"repo", job.Repo, "ref", job.Ref, "sha", job.SHA[:8])
					continue
				}
				if !r.claim(job) {
					continue // parked; the worker that owns the repo runs it
				}
				for {
					r.runOne(ctx, job)
					next, ok := r.release(job.Repo)
					// Shutting down: whatever was parked behind this run
					// is dropped, not started only to be killed.
					for ok && ctx.Err() != nil {
						r.logger.Warn("dropping queued job: runner is stopping",
							"repo", next.Repo, "ref", next.Ref, "sha", next.SHA[:8])
						next, ok = r.release(job.Repo)
					}
					if !ok {
						break
					}
					job = next
				}
			}
		}()
	}
}

// claim marks job's repo as running and returns true, or parks job behind
// the run already in flight for that repo and returns false.
func (r *Runner) claim(job Job) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if parked, busy := r.active[job.Repo]; busy {
		r.active[job.Repo] = append(parked, job)
		return false
	}
	r.active[job.Repo] = nil
	return true
}

// release hands back the next parked job for repo, keeping the repo claimed,
// or frees the repo when nothing is parked.
func (r *Runner) release(repo string) (Job, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	parked := r.active[repo]
	if len(parked) == 0 {
		delete(r.active, repo)
		return Job{}, false
	}
	r.active[repo] = parked[1:]
	return parked[0], true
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
	runID := fmt.Sprintf("%s/%s-%s-%04d", repoDir(job.Repo),
		started.UTC().Format("20060102-150405"), job.SHA[:8], seq)
	dir := filepath.Join(r.cfg.Workdir, "runs", filepath.FromSlash(runID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.logger.Error("create run dir", "dir", dir, "err", err)
		return
	}
	// Recorded before the log exists, so a run page can always tell which
	// repository an in-flight run belongs to (result.json comes at the end).
	if data, err := json.Marshal(job); err == nil {
		if err := os.WriteFile(filepath.Join(dir, "job.json"), data, 0o644); err != nil {
			r.logger.Error("write job", "dir", dir, "err", err)
			return
		}
	}
	logf, err := os.Create(filepath.Join(dir, "log.txt"))
	if err != nil {
		r.logger.Error("create run log", "dir", dir, "err", err)
		return
	}
	defer logf.Close() //nolint:errcheck

	r.logger.Info("run started", "repo", job.Repo, "ref", job.Ref, "sha", job.SHA[:8], "dir", dir)
	r.reporter.Report(ctx, job, runID, "pending", "act: workflows running")

	var env RunEnv
	if r.cfg.Artifacts {
		artDir := filepath.Join(dir, artifactsDirName)
		if err := os.Mkdir(artDir, 0o755); err != nil {
			// Not worth failing the run over: it just runs without artifacts.
			r.logger.Error("create artifact dir", "dir", artDir, "err", err)
		} else {
			env.ArtifactDir = artDir
		}
	}

	code, execErr := r.exec.Execute(ctx, job, env, logf)
	if env.ArtifactDir != "" && len(listArtifactFiles(env.ArtifactDir)) == 0 {
		// Nothing was uploaded; don't leave empty scaffolding in every run dir.
		os.RemoveAll(env.ArtifactDir) //nolint:errcheck
	}
	res := Result{
		Job:        job,
		ExitCode:   code,
		StartedAt:  started,
		FinishedAt: time.Now(),
	}
	interrupted := ctx.Err() != nil
	switch {
	case interrupted:
		res.State = "error"
		res.Error = interruptedMsg
		fmt.Fprintf(logf, "\nsprinkle-runner: %s\n", interruptedMsg)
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
	if interrupted {
		desc = "act: run interrupted (runner stopped)"
	}
	// The result is reported even when ctx is what ended the run: a run
	// that was interrupted must not be left showing as pending.
	reportCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalReportTimeout)
	r.reporter.Report(reportCtx, job, runID, res.State, desc)
	cancel()
	r.logger.Info("run finished", "repo", job.Repo, "sha", job.SHA[:8],
		"state", res.State, "exit", code, "took", res.FinishedAt.Sub(started).Round(time.Millisecond))

	if err := r.prune(job.Repo); err != nil {
		r.logger.Error("prune runs", "repo", job.Repo, "err", err)
	}
}

const (
	interruptedMsg = "the runner stopped before this run finished"
	abandonedMsg   = "the runner was killed before this run finished"

	finalReportTimeout = 15 * time.Second
)

// RecoverAbandoned closes the books on runs a previous process left
// unfinished because it was killed outright (a crash, the OOM killer, a
// power cut): a run dir with its job recorded and no result. Each gets a
// result, a line in its log, and, if the forge still shows that very run as
// pending, an error status, so nothing is left "running" for ever.
//
// Call it before Start: every unfinished run it finds is then one this
// process did not start. It returns how many runs it closed.
func (r *Runner) RecoverAbandoned(ctx context.Context) int {
	base := filepath.Join(r.cfg.Workdir, "runs")
	repos, err := os.ReadDir(base)
	if err != nil {
		return 0
	}
	n := 0
	for _, repo := range repos {
		if !repo.IsDir() {
			continue
		}
		runs, err := os.ReadDir(filepath.Join(base, repo.Name()))
		if err != nil {
			continue
		}
		for _, run := range runs {
			dir := filepath.Join(base, repo.Name(), run.Name())
			if _, err := os.Stat(filepath.Join(dir, "result.json")); err == nil {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, "job.json"))
			if err != nil {
				continue // made before jobs were recorded; nothing to go on
			}
			var job Job
			if err := json.Unmarshal(data, &job); err != nil || job.Validate() != nil || repoDir(job.Repo) != repo.Name() {
				continue
			}
			runID := repo.Name() + "/" + run.Name()
			started := time.Now()
			if info, err := os.Stat(filepath.Join(dir, "job.json")); err == nil {
				started = info.ModTime()
			}
			res := Result{Job: job, State: "error", ExitCode: -1, Error: abandonedMsg,
				StartedAt: started, FinishedAt: time.Now()}
			if out, err := json.MarshalIndent(res, "", "  "); err == nil {
				if err := os.WriteFile(filepath.Join(dir, "result.json"), out, 0o644); err != nil {
					r.logger.Error("write result", "dir", dir, "err", err)
					continue
				}
			}
			if logf, err := os.OpenFile(filepath.Join(dir, "log.txt"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
				fmt.Fprintf(logf, "\nsprinkle-runner: %s\n", abandonedMsg) //nolint:errcheck
				logf.Close()                                               //nolint:errcheck,gosec
			}
			n++
			// Only speak for this run if the forge still shows it as the
			// pending one: the commit may have been built again since.
			if checker, ok := r.reporter.(RunChecker); ok && !checker.StillPending(ctx, job, runID) {
				r.logger.Info("abandoned run closed; status left alone", "run", runID)
				continue
			}
			r.reporter.Report(ctx, job, runID, "error", "act: run interrupted (runner was killed)")
			r.logger.Warn("abandoned run closed", "run", runID, "repo", job.Repo, "sha", job.SHA[:8])
		}
	}
	return n
}

// RunInfo is one persisted run for the /runs listing.
type RunInfo struct {
	ID string
	Result
}

// LogPath resolves a runID (as issued to Reporter and listed by ListRuns) to
// its log file, refusing IDs that would escape the runs directory.
func (r *Runner) LogPath(runID string) (string, bool) {
	parts := strings.Split(runID, "/")
	if len(parts) != 2 || !runSegmentRe.MatchString(parts[0]) || !runSegmentRe.MatchString(parts[1]) {
		return "", false
	}
	p := filepath.Join(r.cfg.Workdir, "runs", parts[0], parts[1], "log.txt")
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

var runSegmentRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// RunResult reads a run's persisted result.json, applying the same segment
// validation as LogPath. ok is false while the run is still in flight (no
// result.json yet) or if the ID is malformed.
func (r *Runner) RunResult(runID string) (*Result, bool) {
	parts := strings.Split(runID, "/")
	if len(parts) != 2 || !runSegmentRe.MatchString(parts[0]) || !runSegmentRe.MatchString(parts[1]) {
		return nil, false
	}
	data, err := os.ReadFile(filepath.Join(r.cfg.Workdir, "runs", parts[0], parts[1], "result.json"))
	if err != nil {
		return nil, false
	}
	var res Result
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, false
	}
	return &res, true
}

// RunRepo returns the repository a run belongs to, as recorded in the run
// dir: job.json from the start of the run, or result.json for runs made
// before job.json existed. The directory name is never turned back into a
// repository name, because "a__b" is both a/b and the repository a__b. ok is
// false for a malformed ID and for a run with neither file.
func (r *Runner) RunRepo(runID string) (string, bool) {
	job, ok := r.runJob(runID)
	return job.Repo, ok
}

// RunScope returns what a visitor needs access to in order to see a run:
// see Job.Scope.
func (r *Runner) RunScope(runID string) (string, bool) {
	job, ok := r.runJob(runID)
	if !ok {
		return "", false
	}
	return job.Scope(), true
}

func (r *Runner) runJob(runID string) (Job, bool) {
	parts := strings.Split(runID, "/")
	if len(parts) != 2 || !runSegmentRe.MatchString(parts[0]) || !runSegmentRe.MatchString(parts[1]) {
		return Job{}, false
	}
	dir := filepath.Join(r.cfg.Workdir, "runs", parts[0], parts[1])
	for _, name := range []string{"job.json", "result.json"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var job Job
		if err := json.Unmarshal(data, &job); err != nil || !repoRe.MatchString(job.Repo) {
			continue
		}
		// A run dir only ever holds runs of the repository it is named for.
		if repoDir(job.Repo) != parts[0] {
			return Job{}, false
		}
		return job, true
	}
	return Job{}, false
}

// ListRuns returns up to limit completed runs, newest first. Runs still in
// flight have no result.json yet and are skipped.
func (r *Runner) ListRuns(limit int) []RunInfo {
	base := filepath.Join(r.cfg.Workdir, "runs")
	repos, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var runs []RunInfo
	for _, repo := range repos {
		if !repo.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(base, repo.Name()))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(base, repo.Name(), e.Name(), "result.json"))
			if err != nil {
				continue
			}
			var res Result
			if err := json.Unmarshal(data, &res); err != nil {
				continue
			}
			runs = append(runs, RunInfo{ID: repo.Name() + "/" + e.Name(), Result: res})
		}
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].StartedAt.After(runs[j].StartedAt) })
	if limit > 0 && len(runs) > limit {
		runs = runs[:limit]
	}
	return runs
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
