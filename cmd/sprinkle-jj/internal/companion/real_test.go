package companion

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/jjtest"
)

// TestWithRealJJServer runs the companion between the fake forge and the
// real thing: upstream's jj-server and its jj client. It checks what the
// fake jj-server cannot: that the fakes behave like the programs they stand
// in for. It runs only where JJ_SERVER_BINS names a directory holding the
// two binaries, `jj-server` and `jj`, built from jj-vcs/jj-server.
func TestWithRealJJServer(t *testing.T) {
	bins := os.Getenv("JJ_SERVER_BINS")
	if bins == "" {
		t.Skip("JJ_SERVER_BINS is not set")
	}
	server, jj := filepath.Join(bins, "jj-server"), filepath.Join(bins, "jj")
	for _, f := range []string{server, jj} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("JJ_SERVER_BINS: %v", err)
		}
	}
	tmp := t.TempDir()

	forge := jjtest.NewForge(t)
	forge.AddUser("alice", aliceToken)
	forge.AddUser("svc", svcToken)
	forge.AddRepo(appRepo, "alice")
	seed := jjtest.NewRepo(t)
	seed.Write("README.md", "hello\n")
	base := seed.Commit("first")
	seed.Run(nil, "push", "-q", forge.Dir(appRepo), "main")

	// jj-server, on a free loopback port.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strings.TrimPrefix(lis.Addr().String(), "127.0.0.1:")
	lis.Close() //nolint:errcheck
	tokenFile := filepath.Join(tmp, "up.token")
	if err := os.WriteFile(tokenFile, []byte(upToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srvCmd := exec.Command(server, "--host", "127.0.0.1", "--port", port, "--store-type", "sqlite",
		"--sqlite-path", filepath.Join(tmp, "meta.db"), "--blob-path", filepath.Join(tmp, "blobs"), "--auth-token-file", tokenFile)
	srvLog, _ := os.Create(filepath.Join(tmp, "jj-server.log"))
	srvCmd.Stdout, srvCmd.Stderr = srvLog, srvLog
	if err := srvCmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		srvCmd.Process.Kill() //nolint:errcheck
		srvCmd.Wait()         //nolint:errcheck
	})
	for i := 0; ; i++ {
		c, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			c.Close() //nolint:errcheck
			break
		}
		if i > 100 {
			log, _ := os.ReadFile(filepath.Join(tmp, "jj-server.log"))
			t.Fatalf("jj-server did not start: %s", log)
		}
		time.Sleep(50 * time.Millisecond)
	}

	svc, err := New(Config{Forge: forge.URL, ForgeToken: svcToken, Upstream: "http://127.0.0.1:" + port, UpstreamToken: upToken,
		StateDir: filepath.Join(tmp, "state"), JJ: jj, PublicURL: "unused"})
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(svc.Handler())
	t.Cleanup(front.Close)

	// Alice asks for her repository; the real importer brings in the history.
	req, _ := http.NewRequest(http.MethodPost, front.URL+"/jj/v1/repos/"+appRepo, nil)
	req.Header.Set("Authorization", "token "+aliceToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		RepoID string `json:"repo_id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&got)
	res.Body.Close() //nolint:errcheck
	if res.StatusCode != http.StatusOK || got.RepoID == "" {
		t.Fatalf("provision: %d %+v", res.StatusCode, got)
	}

	// The real client, through the front door, with alice's forge token.
	home := filepath.Join(tmp, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(home, "config.toml")
	if err := os.WriteFile(cfg, []byte("[user]\nname = \"Alice\"\nemail = \"alice@example.org\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(tmp, "clone")
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command(jj, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
			"XDG_CACHE_HOME="+filepath.Join(home, ".cache"), "JJ_CONFIG="+cfg,
			"JJ_SERVER_USE_DAEMON=0", "JJ_SERVER_CLIENT_AUTH_TOKEN="+aliceToken)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("jj %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(tmp, "server", "clone", "--server", front.URL, got.RepoID, clone)
	if data, err := os.ReadFile(filepath.Join(clone, "README.md")); err != nil || string(data) != "hello\n" {
		t.Fatalf("the clone has README.md = %q, %v", data, err)
	}

	// A change with a bookmark becomes a branch, pushed as alice, and the
	// commit keeps its change ID.
	if err := os.WriteFile(filepath.Join(clone, "one.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(clone, "describe", "-m", "add one.txt")
	run(clone, "bookmark", "create", "feature", "-r", "@")
	want := run(clone, "log", "--no-graph", "-r", "feature", "-T", "commit_id")
	changeID := run(clone, "log", "--no-graph", "-r", "feature", "-T", "change_id")
	svc.Tick()
	if have := forge.Branch(appRepo, "feature"); have != want {
		t.Fatalf("the forge has feature at %q, jj has it at %q", have, want)
	}
	raw, _ := forge.Git(appRepo, "cat-file", "commit", want)
	if !strings.Contains(raw, "\nchange-id "+changeID+"\n") || !strings.Contains(raw, "parent "+base) {
		t.Errorf("the pushed commit lacks its change ID or parent:\n%s", raw)
	}
	if p := forge.Pushes(); len(p) != 1 || p[0].User != "alice" {
		t.Errorf("pushes = %v", p)
	}
	if out, err := forge.Git(appRepo, "fsck", "--strict", "--no-dangling"); err != nil {
		t.Errorf("fsck on the forge: %s", out)
	}

	// A push to the forge with Git reaches the jj repository.
	seed.Write("from-git.txt", "x\n")
	pushed := seed.Commit("pushed with git")
	seed.Run(nil, "push", "-q", forge.Dir(appRepo), "main")
	svc.Tick()
	if have := run(clone, "log", "--no-graph", "-r", "main", "-T", "commit_id"); have != pushed {
		t.Errorf("jj has main at %q after a Git push to %q", have, pushed)
	}

	// Work on no branch shows as in progress, with its diff.
	run(clone, "new", "feature", "-m", "not on a branch yet")
	if err := os.WriteFile(filepath.Join(clone, "two.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wipID := run(clone, "log", "--no-graph", "-r", "@", "-T", "commit_id")
	svc.Tick()
	get := func(path string, into any) int {
		req, _ := http.NewRequest(http.MethodGet, front.URL+path, nil)
		req.Header.Set("Authorization", "token "+aliceToken)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close() //nolint:errcheck
		_ = json.NewDecoder(res.Body).Decode(into)
		return res.StatusCode
	}
	var list wipAnswer
	if code := get("/jj/v1/repos/"+appRepo+"/wip", &list); code != http.StatusOK || len(list.Users) != 1 || len(list.Users[0].Stacks) != 1 {
		t.Fatalf("wip: %d %+v", code, list)
	}
	c := list.Users[0].Stacks[0].Commits[0]
	if c.ID != wipID || c.Subject != "not on a branch yet" || len(c.WorkingCopy) != 1 {
		t.Errorf("wip commit: %+v", c)
	}
	var d wipDiff
	if code := get("/jj/v1/repos/"+appRepo+"/wip/"+wipID, &d); code != http.StatusOK || len(d.Files) != 1 || d.Files[0].Name != "two.txt" {
		t.Errorf("wip diff: %d %+v", code, d)
	}
}
