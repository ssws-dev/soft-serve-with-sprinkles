package runner

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// uploadingExecutor stands in for act: it writes files into the artifact dir
// it was handed, in the layout act uses for a v4 upload.
type uploadingExecutor struct {
	files  map[string]string // path relative to the artifact dir -> content
	gotEnv RunEnv
}

func (u *uploadingExecutor) Execute(_ context.Context, _ Job, env RunEnv, _ io.Writer) (int, error) {
	u.gotEnv = env
	for rel, content := range u.files {
		p := filepath.Join(env.ArtifactDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return 0, err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return 0, err
		}
	}
	return 1, nil // artifacts matter most on a failed run
}

func runOnce(t *testing.T, cfg Config, exec Executor) (*Runner, string) {
	t.Helper()
	cfg.Workdir = t.TempDir()
	r := New(cfg, exec, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.runOne(context.Background(), Job{Repo: "owner/repo", Ref: "refs/heads/main", SHA: testSHA})
	runs := r.ListRuns(0)
	if len(runs) != 1 {
		t.Fatalf("want 1 run, got %d", len(runs))
	}
	return r, runs[0].ID
}

func TestArtifactsStoredListedAndServed(t *testing.T) {
	exec := &uploadingExecutor{files: map[string]string{
		"1/test-results/test-results.zip": "zipbytes",
		"1/baselines/baselines.zip":       "more",
	}}
	r, runID := runOnce(t, Config{Artifacts: true}, exec)

	if exec.gotEnv.ArtifactDir == "" {
		t.Fatal("executor was not handed an artifact dir")
	}
	arts := r.ListArtifacts(runID)
	if len(arts) != 2 || arts[0].Name != "baselines.zip" || arts[1].Name != "test-results.zip" {
		t.Fatalf("unexpected artifacts: %+v", arts)
	}
	if arts[1].Size != int64(len("zipbytes")) {
		t.Errorf("size = %d", arts[1].Size)
	}

	srv := httptest.NewServer((&Server{Runner: r, TriggerSecret: "s", Access: &Access{Public: true}}).Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/runs/" + runID + "/artifacts/test-results.zip")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK || string(body) != "zipbytes" {
		t.Fatalf("download: %d %q", resp.StatusCode, body)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Errorf("Content-Disposition = %q, want attachment", cd)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff")
	}

	// The run page links each artifact.
	resp, err = http.Get(srv.URL + "/runs/" + runID)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close() //nolint:errcheck
	want := `href="/runs/` + runID + `/artifacts/test-results.zip"`
	if !strings.Contains(string(page), want) {
		t.Errorf("run page lacks %s", want)
	}
}

func TestArtifactDownloadRejectsUnknownAndTraversal(t *testing.T) {
	exec := &uploadingExecutor{files: map[string]string{"1/a/a.zip": "x"}}
	r, runID := runOnce(t, Config{Artifacts: true}, exec)
	srv := httptest.NewServer((&Server{Runner: r, TriggerSecret: "s", Access: &Access{Public: true}}).Handler())
	defer srv.Close()

	for _, name := range []string{"nope.zip", "log.txt", "result.json", "..%2Fresult.json", "..%2F..%2Flog.txt"} {
		resp, err := http.Get(srv.URL + "/runs/" + runID + "/artifacts/" + name)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close() //nolint:errcheck
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", name, resp.StatusCode)
		}
	}
	if _, ok := r.ArtifactPath("owner__repo/../..", "a.zip"); ok {
		t.Error("malformed run ID resolved an artifact")
	}
}

func TestArtifactsDisabledByDefault(t *testing.T) {
	exec := &uploadingExecutor{}
	r, runID := runOnce(t, Config{}, exec)
	if exec.gotEnv.ArtifactDir != "" {
		t.Errorf("artifact dir handed out while disabled: %q", exec.gotEnv.ArtifactDir)
	}
	if arts := r.ListArtifacts(runID); arts != nil {
		t.Errorf("artifacts listed while disabled: %+v", arts)
	}
}

func TestEmptyArtifactDirIsRemoved(t *testing.T) {
	r, runID := runOnce(t, Config{Artifacts: true}, &uploadingExecutor{})
	dir, _ := r.artifactDir(runID)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("empty artifact dir left behind: %v", err)
	}
}

func TestArtifactArgs(t *testing.T) {
	e := &ActExecutor{ArtifactAddr: "172.17.0.1"}
	args, err := e.artifactArgs("/runs/x/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--artifact-server-path /runs/x/artifacts", "--artifact-server-port ", "--artifact-server-addr 172.17.0.1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q lack %q", joined, want)
		}
	}
	args, _ = (&ActExecutor{}).artifactArgs("/d")
	if strings.Contains(strings.Join(args, " "), "--artifact-server-addr") {
		t.Error("addr flag passed without an address")
	}
}
