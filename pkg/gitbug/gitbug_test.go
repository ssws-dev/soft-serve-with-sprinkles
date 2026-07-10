package gitbug

import (
	"testing"
	"time"

	"github.com/git-bug/git-bug/entities/bug"
	"github.com/git-bug/git-bug/entities/identity"
	"github.com/git-bug/git-bug/repository"
)

var fixedTime = time.Unix(1700000000, 0)

// fixture is a bare repo seeded with git-bug data through the same entity
// packages the production read path uses.
type fixture struct {
	path string
	repo *repository.GoGitRepo
	who  *identity.Identity
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	path := t.TempDir()
	repo, err := repository.InitBareGoGitRepo(path, namespace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	who, err := identity.NewIdentity(repo, "Test User", "test@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := who.Commit(repo); err != nil {
		t.Fatal(err)
	}
	return &fixture{path: path, repo: repo, who: who}
}

func (f *fixture) createBug(t *testing.T, title, message string) *bug.Bug {
	t.Helper()
	b, _, err := bug.Create(f.who, fixedTime.Unix(), title, message, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(f.repo); err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *fixture) comment(t *testing.T, b *bug.Bug, message string) {
	t.Helper()
	if _, _, err := bug.AddComment(b, f.who, fixedTime.Unix()+60, message, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(f.repo); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) close(t *testing.T, b *bug.Bug) {
	t.Helper()
	if _, err := bug.Close(b, f.who, fixedTime.Unix()+120, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(f.repo); err != nil {
		t.Fatal(err)
	}
}

func TestIssuesReadsBugsFromBareRepo(t *testing.T) {
	f := newFixture(t)
	open := f.createBug(t, "dark mode flickers", "the SPA flashes light theme")
	f.comment(t, open, "confirmed, it's the useEffect")
	closed := f.createBug(t, "emoji truncation", "activity feed mangles emoji")
	f.close(t, closed)

	issues, err := Issues(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 2 {
		t.Fatalf("got %d issues, want 2", len(issues))
	}

	byTitle := map[string]Issue{}
	for _, is := range issues {
		byTitle[is.Title] = is
	}

	o, ok := byTitle["dark mode flickers"]
	if !ok {
		t.Fatal("open bug missing from list")
	}
	if o.State != "open" {
		t.Errorf("state = %q, want open", o.State)
	}
	if o.Author != "Test User" {
		t.Errorf("author = %q, want Test User", o.Author)
	}
	if o.CommentCount != 2 || len(o.Comments) != 2 {
		t.Fatalf("comment count = %d/%d, want 2 (description + comment)", o.CommentCount, len(o.Comments))
	}
	if o.Comments[0].Body != "the SPA flashes light theme" {
		t.Errorf("description body = %q", o.Comments[0].Body)
	}
	if o.Comments[1].Body != "confirmed, it's the useEffect" {
		t.Errorf("comment body = %q", o.Comments[1].Body)
	}
	if o.Comments[1].CreatedAt.IsZero() {
		t.Error("comment timestamp is zero")
	}
	if o.ShortID == "" || o.ID == "" || len(o.ShortID) >= len(o.ID) {
		t.Errorf("bad ids: full=%q short=%q", o.ID, o.ShortID)
	}

	c, ok := byTitle["emoji truncation"]
	if !ok {
		t.Fatal("closed bug missing from list")
	}
	if c.State != "closed" {
		t.Errorf("state = %q, want closed", c.State)
	}
	if !c.LastEditedAt.After(c.CreatedAt) {
		t.Errorf("lastEdited %v should be after created %v", c.LastEditedAt, c.CreatedAt)
	}
}

func TestIssuesEmptyRepoIsNotAnError(t *testing.T) {
	path := t.TempDir()
	repo, err := repository.InitBareGoGitRepo(path, namespace)
	if err != nil {
		t.Fatal(err)
	}
	_ = repo.Close()

	issues, err := Issues(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("got %d issues from empty repo, want 0", len(issues))
	}
}

func TestIssuesServedFromCacheUntilRefsChange(t *testing.T) {
	f := newFixture(t)
	f.createBug(t, "first bug", "body")

	if _, err := Issues(f.path); err != nil {
		t.Fatal(err)
	}
	before := fullReads
	if _, err := Issues(f.path); err != nil {
		t.Fatal(err)
	}
	if fullReads != before {
		t.Fatalf("unchanged repo triggered a full re-read (%d -> %d)", before, fullReads)
	}

	// A new bug moves refs/bugs/* and must invalidate the cache.
	f.createBug(t, "second bug", "body")
	issues, err := Issues(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if fullReads != before+1 {
		t.Fatalf("changed repo did not trigger a re-read (%d -> %d)", before, fullReads)
	}
	if len(issues) != 2 {
		t.Fatalf("got %d issues after second bug, want 2", len(issues))
	}
}

func TestGetByFullIDAndPrefix(t *testing.T) {
	f := newFixture(t)
	f.createBug(t, "target", "body")

	all, err := Issues(f.path)
	if err != nil {
		t.Fatal(err)
	}
	full := all[0].ID

	got, ok, err := Get(f.path, full)
	if err != nil || !ok {
		t.Fatalf("full-id lookup failed: ok=%v err=%v", ok, err)
	}
	if got.Title != "target" {
		t.Errorf("title = %q", got.Title)
	}

	got, ok, err = Get(f.path, full[:7])
	if err != nil || !ok {
		t.Fatalf("prefix lookup failed: ok=%v err=%v", ok, err)
	}
	if got.ID != full {
		t.Errorf("prefix resolved to %q, want %q", got.ID, full)
	}

	if _, ok, _ := Get(f.path, "ffffffff"); ok {
		t.Error("nonexistent id should not resolve")
	}
}
