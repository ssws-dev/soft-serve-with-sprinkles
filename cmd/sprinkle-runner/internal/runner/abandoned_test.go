package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// report is one call to a recordingReporter.
type report struct {
	job         Job
	runID       string
	state, desc string
	ctxErr      error // the context's state when the report was made
}

type recordingReporter struct {
	mu      sync.Mutex
	reports []report
	// pending, when non-nil, makes the reporter a RunChecker that answers
	// from this map (by run ID).
	pending map[string]bool
}

func (r *recordingReporter) Report(ctx context.Context, job Job, runID, state, desc string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, report{job, runID, state, desc, ctx.Err()})
}

func (r *recordingReporter) all() []report {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]report(nil), r.reports...)
}

// checkingReporter adds RunChecker to a recordingReporter.
type checkingReporter struct{ *recordingReporter }

func (r checkingReporter) StillPending(_ context.Context, _ Job, runID string) bool {
	return r.pending[runID]
}

// ctxExecutor runs until its context ends, like act being killed.
type ctxExecutor struct {
	started chan Job
}

func (e *ctxExecutor) Execute(ctx context.Context, job Job, _ RunEnv, logw io.Writer) (int, error) {
	fmt.Fprintln(logw, "working") //nolint:errcheck
	e.started <- job
	<-ctx.Done()
	return -1, ctx.Err()
}

func jobFor(repo string, n int) Job {
	return Job{Repo: repo, Ref: "refs/heads/main", SHA: fmt.Sprintf("%040x", n)}
}

// A run cut short by the runner stopping still reports its end, so the
// forge does not show it as running for ever; and jobs waiting behind it
// are dropped without a word to the forge, not started and killed.
func TestInterruptedRunReportsItsEnd(t *testing.T) {
	rep := &recordingReporter{}
	exec := &ctxExecutor{started: make(chan Job, 4)}
	workdir := t.TempDir()
	r := New(Config{Workdir: workdir, Concurrency: 2}, exec, rep, nil)
	ctx, stop := context.WithCancel(context.Background())
	r.Start(ctx)

	// Two workers: the first and third jobs run; the second is for the
	// first one's repository, so it is parked behind it; the fourth waits
	// in the queue.
	running := jobFor("team/app", 1)
	parked := jobFor("team/app", 2)
	alsoRunning := jobFor("team/other", 3)
	queued := jobFor("team/third", 4)
	for _, j := range []Job{running, parked, alsoRunning, queued} {
		if err := r.Enqueue(j); err != nil {
			t.Fatal(err)
		}
	}
	<-exec.started
	<-exec.started
	stop()
	done := make(chan struct{})
	go func() { r.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("runner did not stop")
	}

	// Each run that started reports pending and then its end; the parked
	// and the queued job are never mentioned.
	byJob := map[Job][]report{}
	for _, rp := range rep.all() {
		byJob[rp.job] = append(byJob[rp.job], rp)
	}
	if len(byJob[parked]) != 0 || len(byJob[queued]) != 0 {
		t.Fatalf("jobs that never ran were reported: %+v", rep.all())
	}
	var last report
	for _, job := range []Job{running, alsoRunning} {
		reports := byJob[job]
		if len(reports) != 2 || reports[0].state != "pending" {
			t.Fatalf("%s: reports = %+v, want pending then error", job.Repo, reports)
		}
		last = reports[1]
		if last.state != "error" || !strings.Contains(last.desc, "interrupted") {
			t.Fatalf("%s: final report = %+v", job.Repo, last)
		}
		if last.ctxErr != nil {
			t.Fatalf("the final report was made with a dead context (%v): it would never be sent", last.ctxErr)
		}
		if last.runID != reports[0].runID {
			t.Fatalf("final report is for run %q, pending was %q", last.runID, reports[0].runID)
		}
	}

	res, ok := r.RunResult(last.runID)
	if !ok || res.State != "error" || res.Error != interruptedMsg {
		t.Fatalf("result = %+v, %v", res, ok)
	}
	logPath, _ := r.LogPath(last.runID)
	if data, _ := os.ReadFile(logPath); !strings.Contains(string(data), interruptedMsg) {
		t.Fatalf("log does not say the run was interrupted: %q", data)
	}
	// Only the two runs that started ever had a run dir.
	if dirs, _ := filepath.Glob(filepath.Join(workdir, "runs", "*", "*")); len(dirs) != 2 {
		t.Fatalf("run dirs = %v", dirs)
	}
	// A recovery pass afterwards finds nothing left open.
	if n := r.RecoverAbandoned(context.Background()); n != 0 {
		t.Fatalf("RecoverAbandoned closed %d runs after a clean stop", n)
	}
}

// writeRun makes a run dir as a killed process would have left it.
func writeRun(t *testing.T, workdir, runID string, job *Job, result bool) string {
	t.Helper()
	dir := filepath.Join(workdir, "runs", filepath.FromSlash(runID))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if job != nil {
		data, _ := json.Marshal(job)
		if err := os.WriteFile(filepath.Join(dir, "job.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "log.txt"), []byte("half a log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if result {
		data, _ := json.Marshal(Result{Job: *job, State: "success"})
		if err := os.WriteFile(filepath.Join(dir, "result.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Runs a killed process left open are closed at the next start: a result,
// a line in the log, and an error status, but only for a run the forge
// still shows as the pending one.
func TestRecoverAbandonedRuns(t *testing.T) {
	workdir := t.TempDir()
	app, other := jobFor("team/app", 1), jobFor("team/other", 2)
	rebuilt := jobFor("team/app", 3)
	wrongDir := jobFor("team/elsewhere", 4)

	open := writeRun(t, workdir, "team__app/20261225-000000-00000001-0001", &app, false)
	superseded := writeRun(t, workdir, "team__app/20261225-000001-00000003-0002", &rebuilt, false)
	finished := writeRun(t, workdir, "team__other/20261225-000000-00000002-0001", &other, true)
	legacy := writeRun(t, workdir, "team__other/20261224-000000-00000002-0001", nil, false)
	// A job record that names another repository than its directory.
	mismatched := writeRun(t, workdir, "team__other/20261225-000002-00000004-0003", &wrongDir, false)

	rep := checkingReporter{&recordingReporter{pending: map[string]bool{
		"team__app/20261225-000000-00000001-0001": true,
		// the rebuilt commit has been reported on by a later run
		"team__app/20261225-000001-00000003-0002": false,
	}}}
	r := New(Config{Workdir: workdir}, &fakeExecutor{}, rep, nil)

	if n := r.RecoverAbandoned(context.Background()); n != 2 {
		t.Fatalf("closed %d runs, want 2", n)
	}
	reports := rep.all()
	if len(reports) != 1 || reports[0].state != "error" || reports[0].job != app ||
		reports[0].runID != "team__app/20261225-000000-00000001-0001" {
		t.Fatalf("reports = %+v", reports)
	}
	for _, dir := range []string{open, superseded} {
		var res Result
		data, err := os.ReadFile(filepath.Join(dir, "result.json"))
		if err != nil || json.Unmarshal(data, &res) != nil || res.State != "error" || res.Error != abandonedMsg {
			t.Fatalf("%s: result = %s, %v", dir, data, err)
		}
		if log, _ := os.ReadFile(filepath.Join(dir, "log.txt")); !strings.HasPrefix(string(log), "half a log\n") ||
			!strings.Contains(string(log), abandonedMsg) {
			t.Fatalf("%s: log = %q", dir, log)
		}
	}
	// Finished runs, runs from before jobs were recorded, and records that
	// do not belong where they are, are left exactly as found.
	if data, _ := os.ReadFile(filepath.Join(finished, "result.json")); !strings.Contains(string(data), `"success"`) {
		t.Fatalf("finished run rewritten: %s", data)
	}
	for _, dir := range []string{legacy, mismatched} {
		if _, err := os.Stat(filepath.Join(dir, "result.json")); err == nil {
			t.Fatalf("%s was given a result", dir)
		}
	}
	// The closed runs now show up as finished, and a second pass is a no-op.
	if res, ok := r.RunResult("team__app/20261225-000000-00000001-0001"); !ok || res.State != "error" {
		t.Fatalf("closed run not readable: %+v %v", res, ok)
	}
	if n := r.RecoverAbandoned(context.Background()); n != 0 || len(rep.all()) != 1 {
		t.Fatalf("second pass closed %d runs, reports %d", n, len(rep.all()))
	}

	// A reporter that cannot check reports every abandoned run.
	plain := &recordingReporter{}
	workdir2 := t.TempDir()
	writeRun(t, workdir2, "team__app/20261225-000000-00000001-0001", &app, false)
	if n := New(Config{Workdir: workdir2}, &fakeExecutor{}, plain, nil).RecoverAbandoned(context.Background()); n != 1 || len(plain.all()) != 1 {
		t.Fatalf("plain reporter: closed %d, reports %d", n, len(plain.all()))
	}
}

func TestStillPending(t *testing.T) {
	job := jobFor("team/app", 1)
	const runID = "team__app/20261225-000000-00000001-0001"
	var answer string
	code := http.StatusOK
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/team/app/statuses" || r.URL.Query().Get("sha") != job.SHA ||
			r.Header.Get("Authorization") != "token tok" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(code)
		io.WriteString(w, answer) //nolint:errcheck
	}))
	defer forge.Close()
	rep := &StatusReporter{APIURL: forge.URL, Token: "tok", PublicURL: "https://ci.example.test"}
	status := func(state, link string) string {
		return fmt.Sprintf(`{"statuses":[{"context":"other","state":"pending","targetUrl":"x"},{"context":"sprinkle-runner","state":%q,"targetUrl":%q}]}`, state, link)
	}
	mine := "https://ci.example.test/runs/" + runID
	for name, c := range map[string]struct {
		answer string
		code   int
		want   bool
	}{
		"this run, pending":          {status("pending", mine), 200, true},
		"this run, with a grant":     {status("pending", mine+"?grant=1.ab"), 200, true},
		"this run, already finished": {status("success", mine), 200, false},
		"a later run of the commit":  {status("pending", "https://ci.example.test/runs/team__app/20261226-000000-00000001-0009"), 200, false},
		"no status from this runner": {`{"statuses":[{"context":"other","state":"pending","targetUrl":"x"}]}`, 200, false},
		"forge says no":              {`{"error":"repository not found"}`, 404, false},
		"forge answers nonsense":     {`<html>`, 200, false},
	} {
		answer, code = c.answer, c.code
		if got := rep.StillPending(context.Background(), job, runID); got != c.want {
			t.Errorf("%s: StillPending = %v", name, got)
		}
	}
	forge.Close()
	if rep.StillPending(context.Background(), job, runID) {
		t.Error("forge unreachable: StillPending = true")
	}
}
