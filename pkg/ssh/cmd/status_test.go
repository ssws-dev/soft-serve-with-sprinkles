package cmd

import (
	"context"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssws.dev/soft/pkg/access"
	"ssws.dev/soft/pkg/backend"
	"ssws.dev/soft/pkg/cigrant"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/proto"
	"ssws.dev/soft/pkg/store"
)

const (
	testRunner      = "https://ci.example.test"
	testFallback    = "http://fallback.example.test:8977"
	testGrantSecret = "status-test-secret"
)

// commitInto adds an empty commit to a bare repository on the given branch
// and returns its hash.
func commitInto(t *testing.T, ctx context.Context, repo, branch, msg string) string {
	t.Helper()
	dir := filepath.Join(config.FromContext(ctx).DataPath, "repos", repo+".git")
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir,
			"-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tree := git("hash-object", "-t", "tree", "-w", "--stdin", "--literally")
	sha := git("commit-tree", tree, "-m", msg)
	git("update-ref", "refs/heads/"+branch, sha)
	return sha
}

// statusFixture is a server with the runner configured, an owner, and a
// private and a public repository, each with a commit on main (HEAD) that
// has one status linking to the runner and one linking elsewhere.
func statusFixture(t *testing.T) (ctx, owner context.Context, shas map[string]string) {
	t.Helper()
	ctx, be := newAuthTestContext(t)
	cfg := config.FromContext(ctx)
	cfg.Statuses.RunnerURL = testRunner + ", " + testFallback
	cfg.Statuses.GrantSecret = testGrantSecret

	owner = withUser(t, ctx, be, "owner", false)
	ou := proto.UserFromContext(owner)
	shas = map[string]string{}
	for name, private := range map[string]bool{"secret": true, "open": false} {
		rr, err := be.CreateRepository(ctx, name, ou, proto.RepositoryOptions{Private: private})
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(cfg.DataPath, "repos", name+".git")
		if out, err := exec.Command("git", "-C", dir, "symbolic-ref", "HEAD", "refs/heads/main").CombinedOutput(); err != nil {
			t.Fatalf("symbolic-ref: %v\n%s", err, out)
		}
		sha := commitInto(t, ctx, name, "main", "first")
		shas[name] = sha
		st := store.FromContext(ctx)
		for _, s := range [][3]string{
			{"sprinkle-runner", "success", testRunner + "/runs/" + name + "/1"},
			{"fallback", "success", testFallback + "/runs/" + name + "/2"},
			{"elsewhere", "failure", "https://other.example.test/build/7"},
		} {
			if err := st.SetCommitStatus(ctx, db.FromContext(ctx), rr.ID(), sha, s[0], s[1], "said\tso\x1b[31m\nreally", s[2], ou.ID()); err != nil {
				t.Fatal(err)
			}
		}
	}
	return ctx, owner, shas
}

// statusLines parses the command's output into the header and a map of
// context -> fields.
func statusLines(t *testing.T, out string) (header string, byContext map[string][]string) {
	t.Helper()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	byContext = map[string][]string{}
	for _, l := range lines[1:] {
		f := strings.Split(l, "\t")
		if len(f) != 4 {
			t.Fatalf("status line has %d fields, want 4: %q", len(f), l)
		}
		byContext[f[1]] = f
	}
	return lines[0], byContext
}

func TestStatusPrintsStatusesWithGrantedRunLinks(t *testing.T) {
	_, owner, shas := statusFixture(t)

	out, _, err := runRepoOutput(t, owner, "status", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(out, "\x1b\r") {
		t.Fatalf("output carries control characters: %q", out)
	}
	header, st := statusLines(t, out)
	if want := shas["secret"] + " failure"; header != want {
		t.Fatalf("header = %q, want %q", header, want)
	}
	if got := st["elsewhere"]; got[0] != "failure" || got[2] != "said so [31m really" ||
		got[3] != "https://other.example.test/build/7" {
		t.Fatalf("elsewhere line = %q", got)
	}

	// The runner link carries a grant the runner will accept for this
	// repository, and only for this one.
	u, err := url.Parse(st["sprinkle-runner"][3])
	if err != nil {
		t.Fatal(err)
	}
	grant := u.Query().Get(cigrant.Param)
	if _, ok := cigrant.Verify(testGrantSecret, "secret", grant, time.Now()); !ok {
		t.Fatalf("runner link has no valid grant: %q", u.String())
	}
	if _, ok := cigrant.Verify(testGrantSecret, "open", grant, time.Now()); ok {
		t.Fatal("grant for one repository opens another")
	}
	u.RawQuery = ""
	if u.String() != testRunner+"/runs/secret/1" {
		t.Fatalf("runner link changed beyond the grant: %q", u.String())
	}

	// Every listed runner's links get one, the fallback's too.
	fu, err := url.Parse(st["fallback"][3])
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cigrant.Verify(testGrantSecret, "secret", fu.Query().Get(cigrant.Param), time.Now()); !ok {
		t.Fatalf("fallback runner link has no valid grant: %q", fu.String())
	}
	fu.RawQuery = ""
	if fu.String() != testFallback+"/runs/secret/2" {
		t.Fatalf("fallback link changed beyond the grant: %q", fu.String())
	}

	// A repository anyone can read gets a grant too, for that repository.
	out, _, err = runRepoOutput(t, owner, "status", "open", "main")
	if err != nil {
		t.Fatal(err)
	}
	_, st = statusLines(t, out)
	pu, err := url.Parse(st["sprinkle-runner"][3])
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cigrant.Verify(testGrantSecret, "open", pu.Query().Get(cigrant.Param), time.Now()); !ok {
		t.Fatalf("public runner link has no valid grant: %q", st["sprinkle-runner"][3])
	}
}

func TestStatusResolvesRevisions(t *testing.T) {
	ctx, owner, shas := statusFixture(t)
	second := commitInto(t, ctx, "secret", "topic", "second")

	// A commit with no statuses says so, by branch name and by hash.
	for _, rev := range []string{"topic", second, second[:10]} {
		out, _, err := runRepoOutput(t, owner, "status", "secret", rev)
		if err != nil {
			t.Fatalf("%s: %v", rev, err)
		}
		if out != second+" no statuses\n" {
			t.Fatalf("%s: output = %q", rev, out)
		}
	}
	out, _, err := runRepoOutput(t, owner, "status", "secret", shas["secret"])
	if err != nil || !strings.HasPrefix(out, shas["secret"]+" failure\n") {
		t.Fatalf("by hash: %q, %v", out, err)
	}

	for _, rev := range []string{"nope", "--all", "-h", ""} {
		if out, _, err := runRepoOutput(t, owner, "status", "secret", "--", rev); err == nil {
			t.Fatalf("revision %q accepted: %q", rev, out)
		}
	}
}

func TestStatusNeedsReadAccess(t *testing.T) {
	ctx, owner, _ := statusFixture(t)
	be := backend.FromContext(ctx)
	stranger := withUser(t, ctx, be, "stranger", false)

	// The private repository gives a stranger and an anonymous caller the
	// same answer as a repository that does not exist, and no grant.
	for name, c := range map[string]context.Context{"stranger": stranger, "anonymous": ctx} {
		_, _, missing := runRepoOutput(t, c, "status", "no-such-repo")
		if missing == nil {
			t.Fatalf("%s: missing repository accepted", name)
		}
		out, errOut, err := runRepoOutput(t, c, "status", "secret")
		if err == nil || err.Error() != missing.Error() {
			t.Fatalf("%s: err = %v, want %v", name, err, missing)
		}
		if strings.Contains(out+errOut, cigrant.Param+"=") || strings.Contains(out+errOut, "sprinkle-runner") {
			t.Fatalf("%s: output leaks statuses: %q %q", name, out, errOut)
		}
	}

	// A read-only collaborator may see them, grant included.
	if err := be.AddCollaborator(owner, "secret", "stranger", access.ReadOnlyAccess); err != nil {
		t.Fatal(err)
	}
	out, _, err := runRepoOutput(t, stranger, "status", "secret")
	if err != nil {
		t.Fatal(err)
	}
	_, st := statusLines(t, out)
	u, err := url.Parse(st["sprinkle-runner"][3])
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cigrant.Verify(testGrantSecret, "secret", u.Query().Get(cigrant.Param), time.Now()); !ok {
		t.Fatalf("collaborator's runner link has no valid grant: %q", u.String())
	}
}
