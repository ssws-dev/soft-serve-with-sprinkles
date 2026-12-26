package web

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseChangeID(t *testing.T) {
	const id = "nqxxttvktmwrwywozvwxotqmpyxvxkws"
	cases := []struct{ name, raw, want string }{
		{"jj commit", "tree abc\nauthor A <a@b> 1 +0000\ncommitter A <a@b> 1 +0000\nchange-id " + id + "\n\nmsg\n", id},
		{"plain git commit", "tree abc\nauthor A <a@b> 1 +0000\ncommitter A <a@b> 1 +0000\n\nmsg\n", ""},
		{"only in the message", "tree abc\nauthor A <a@b> 1 +0000\n\nsubject\n\nchange-id " + id + "\n", ""},
		{"wrong alphabet", "tree abc\nchange-id 0123456789abcdef0123456789abcdef\n\nmsg\n", ""},
		{"wrong length", "tree abc\nchange-id " + id[:31] + "\n\nmsg\n", ""},
		{"markup in the value", "tree abc\nchange-id <script>alert(1)</script>\n\nmsg\n", ""},
	}
	for _, c := range cases {
		if got := parseChangeID([]byte(c.raw)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestChangeIDsReadsAPageWithOneProcess(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r.git")
	git := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"--git-dir", dir}, args...)...)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "init", "-q", "--bare", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	tree := git("", "hash-object", "-t", "tree", "-w", "--stdin")
	const id = "nqxxttvktmwrwywozvwxotqmpyxvxkws"
	who := "A <a@example.com> 1700000000 +0000"
	// The second commit's message is long and holds a blank line, so a
	// reader that loses its place in the batch would show it on the third.
	withID := git("tree "+tree+"\nauthor "+who+"\ncommitter "+who+"\nchange-id "+id+"\n\nmade with jj\n", "hash-object", "-t", "commit", "-w", "--stdin")
	plain := git("tree "+tree+"\nparent "+withID+"\nauthor "+who+"\ncommitter "+who+"\n\nplain\n\n"+strings.Repeat("body line\n", 200), "hash-object", "-t", "commit", "-w", "--stdin")
	const id2 = "kkkkkkkkllllllllmmmmmmmmnnnnnnnn"
	second := git("tree "+tree+"\nparent "+plain+"\nauthor "+who+"\ncommitter "+who+"\nchange-id "+id2+"\n\nalso jj\n", "hash-object", "-t", "commit", "-w", "--stdin")

	got, err := changeIDs(context.Background(), dir, []string{second, plain, withID, strings.Repeat("0", 40), tree})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[withID] != id || got[second] != id2 {
		t.Fatalf("got %v", got)
	}

	metas := []commitMeta{{SHA: second}, {SHA: plain}, {SHA: withID}}
	attachChangeIDs(context.Background(), dir, metas)
	if metas[0].ChangeID != id2 || metas[1].ChangeID != "" || metas[2].ChangeID != id {
		t.Fatalf("attached %q %q %q", metas[0].ChangeID, metas[1].ChangeID, metas[2].ChangeID)
	}
}
