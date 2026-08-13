package gitappraise

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/git-appraise/repository"
	"github.com/google/git-appraise/review/comment"
	"github.com/google/git-appraise/review/request"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func commitFile(t *testing.T, dir, name, content, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", message)
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out[:40])
}

// fixture builds a repo with a main branch and a feature branch carrying one
// reviewable commit, and returns (dir, featureSHA).
func fixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	// runGit passes an identity in the environment, but git-appraise shells out
	// to git through its own repository.GitRepo, which does not inherit it. On
	// a developer machine a global user.name/user.email covers that; a CI
	// container has neither and every note write fails with "Author identity
	// unknown". Write the identity into the repo so the fixture stands alone.
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	commitFile(t, dir, "README.md", "base\n", "base")
	runGit(t, dir, "checkout", "-q", "-b", "feature")
	sha := commitFile(t, dir, "work.txt", "work\n", "feat: work")
	return dir, sha
}

func openRepo(t *testing.T, dir string) *repository.GitRepo {
	t.Helper()
	repo, err := repository.NewGitRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func addRequest(t *testing.T, dir, revision, desc, ts string) {
	t.Helper()
	repo := openRepo(t, dir)
	req := request.New("alice@example.com", []string{"bob@example.com"},
		"refs/heads/feature", "refs/heads/main", desc)
	req.Timestamp = ts
	note, err := req.Write()
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.AppendNote(ReviewsRef, revision, note); err != nil {
		t.Fatal(err)
	}
}

func addComment(t *testing.T, dir, revision string, c comment.Comment) string {
	t.Helper()
	repo := openRepo(t, dir)
	note, err := c.Write()
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.AppendNote(DiscussRef, revision, note); err != nil {
		t.Fatal(err)
	}
	hash, err := c.Hash()
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestReviewsEmptyRepo(t *testing.T) {
	dir, _ := fixture(t)
	reviews, err := Reviews(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reviews) != 0 {
		t.Fatalf("expected no reviews, got %d", len(reviews))
	}
}

func TestReviewsAndThreads(t *testing.T) {
	dir, sha := fixture(t)
	addRequest(t, dir, sha, "Add work\n\nLonger explanation.", "1700000100")

	top := comment.New("bob@example.com", "Rename this file?")
	top.Timestamp = "1700000200"
	topHash := addComment(t, dir, sha, top)

	reply := comment.New("alice@example.com", "Done.")
	reply.Timestamp = "1700000300"
	reply.Parent = topHash
	addComment(t, dir, sha, reply)

	inline := comment.New("bob@example.com", "Inline nit.")
	inline.Timestamp = "1700000400"
	inline.Location = &comment.Location{
		Commit: sha,
		Path:   "work.txt",
		Range:  &comment.Range{StartLine: 1},
	}
	addComment(t, dir, sha, inline)

	reviews, err := Reviews(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reviews) != 1 {
		t.Fatalf("got %d reviews, want 1", len(reviews))
	}
	r := reviews[0]
	if r.Revision != sha || r.ShortRev != sha[:12] {
		t.Errorf("revision = %s / %s", r.Revision, r.ShortRev)
	}
	if r.Summary != "Add work" || r.Requester != "alice@example.com" {
		t.Errorf("summary/requester = %q / %q", r.Summary, r.Requester)
	}
	if r.State != "open" || r.Verdict != "" {
		t.Errorf("state/verdict = %s/%s, want open/\"\"", r.State, r.Verdict)
	}
	if r.TargetRef != "refs/heads/main" || r.ReviewRef != "refs/heads/feature" {
		t.Errorf("refs = %s ← %s", r.TargetRef, r.ReviewRef)
	}
	if r.CreatedAt.Unix() != 1700000100 {
		t.Errorf("createdAt = %v", r.CreatedAt)
	}
	if r.CommentCount != 3 || len(r.Comments) != 3 {
		t.Fatalf("comments = %d (count %d), want 3", len(r.Comments), r.CommentCount)
	}
	// thread order: top (depth 0) → reply (depth 1); inline after (depth 0)
	if r.Comments[0].Body != "Rename this file?" || r.Comments[0].Depth != 0 {
		t.Errorf("comment[0] = %+v", r.Comments[0])
	}
	if r.Comments[1].Body != "Done." || r.Comments[1].Depth != 1 {
		t.Errorf("comment[1] = %+v", r.Comments[1])
	}
	if r.Comments[2].Location != "work.txt:1" {
		t.Errorf("comment[2].Location = %q, want work.txt:1", r.Comments[2].Location)
	}
}

func TestSubmittedAndVerdict(t *testing.T) {
	dir, sha := fixture(t)
	addRequest(t, dir, sha, "Add work", "1700000100")

	lgtm := comment.New("bob@example.com", "LGTM")
	lgtm.Timestamp = "1700000200"
	resolved := true
	lgtm.Resolved = &resolved
	addComment(t, dir, sha, lgtm)

	// merge the reviewed commit into the target ref → submitted
	runGit(t, dir, "checkout", "-q", "main")
	runGit(t, dir, "merge", "-q", "--no-ff", "-m", "merge feature", "feature")

	reviews, err := Reviews(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reviews) != 1 {
		t.Fatalf("got %d reviews, want 1", len(reviews))
	}
	if reviews[0].State != "submitted" {
		t.Errorf("state = %s, want submitted", reviews[0].State)
	}
	if reviews[0].Verdict != "approved" {
		t.Errorf("verdict = %s, want approved", reviews[0].Verdict)
	}
}

func TestCacheInvalidation(t *testing.T) {
	dir, sha := fixture(t)
	addRequest(t, dir, sha, "Add work", "1700000100")

	if _, err := Reviews(dir); err != nil {
		t.Fatal(err)
	}
	before := fullReads
	if _, err := Reviews(dir); err != nil {
		t.Fatal(err)
	}
	if fullReads != before {
		t.Fatalf("unchanged repo triggered a full read")
	}

	c := comment.New("bob@example.com", "new comment")
	c.Timestamp = "1700000500"
	addComment(t, dir, sha, c)

	reviews, err := Reviews(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fullReads != before+1 {
		t.Fatalf("comment push did not invalidate the cache")
	}
	if reviews[0].CommentCount != 1 {
		t.Errorf("commentCount = %d, want 1", reviews[0].CommentCount)
	}
}

func TestGet(t *testing.T) {
	dir, sha := fixture(t)
	addRequest(t, dir, sha, "Add work", "1700000100")

	if r, ok, err := Get(dir, sha); err != nil || !ok || r.Revision != sha {
		t.Errorf("full sha: ok=%v err=%v", ok, err)
	}
	if r, ok, err := Get(dir, sha[:8]); err != nil || !ok || r.Revision != sha {
		t.Errorf("prefix: ok=%v err=%v", ok, err)
	}
	if _, ok, err := Get(dir, "ffffffff"); err != nil || ok {
		t.Errorf("missing: ok=%v err=%v", ok, err)
	}
}
