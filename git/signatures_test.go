package git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/soft-serve/git"
	gossh "golang.org/x/crypto/ssh"
)

// sigFixture builds a repo with one SSH-signed commit and one unsigned
// commit, returning (repoDir, signedSHA, unsignedSHA, pubkeyLine).
func sigFixture(t *testing.T) (string, string, string, string) {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not available")
	}
	dir := t.TempDir()
	keyDir := t.TempDir()
	keyPath := filepath.Join(keyDir, "id_ed25519")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", keyPath).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	pub, err := os.ReadFile(keyPath + ".pub")
	if err != nil {
		t.Fatal(err)
	}

	runGitAt(t, dir, "2026-01-01T10:00:00Z", "init", "-b", "main")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "config", "gpg.format", "ssh")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "config", "user.signingkey", keyPath)

	mustWrite(t, filepath.Join(dir, "a.txt"), "one\n")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "commit", "-S", "-m", "signed commit")
	signed := revParse(t, dir, "HEAD")

	mustWrite(t, filepath.Join(dir, "b.txt"), "two\n")
	runGitAt(t, dir, "2026-01-02T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-02T10:00:00Z", "commit", "--no-gpg-sign", "-m", "unsigned commit")
	unsigned := revParse(t, dir, "HEAD")

	return dir, signed, unsigned, strings.TrimSpace(string(pub))
}

func revParse(t *testing.T, dir, rev string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", rev).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestCommitSignatures(t *testing.T) {
	dir, signed, unsigned, pub := sigFixture(t)

	signers := filepath.Join(t.TempDir(), "allowed_signers")
	if err := os.WriteFile(signers, []byte("* "+pub+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	repo, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sigs, err := repo.CommitSignatures(signers, []string{signed, unsigned})
	if err != nil {
		t.Fatal(err)
	}

	s := sigs[signed]
	if !s.Present || !s.Verified {
		t.Errorf("signed commit = %+v, want present+verified", s)
	}
	// git's %GF for SSH keys is the SHA256 fingerprint — must match what
	// x/crypto/ssh computes for the same key, since the web layer maps
	// fingerprints back to Soft Serve users this way.
	pk, _, _, _, err := gossh.ParseAuthorizedKey([]byte(pub))
	if err != nil {
		t.Fatal(err)
	}
	if want := gossh.FingerprintSHA256(pk); s.Fingerprint != want {
		t.Errorf("fingerprint = %q, want %q", s.Fingerprint, want)
	}

	u := sigs[unsigned]
	if u.Present || u.Verified {
		t.Errorf("unsigned commit = %+v, want absent", u)
	}

	// a signature from a key NOT in allowed_signers is present but unverified
	empty := filepath.Join(t.TempDir(), "empty_signers")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	sigs, err = repo.CommitSignatures(empty, []string{signed})
	if err != nil {
		t.Fatal(err)
	}
	s = sigs[signed]
	if !s.Present || s.Verified {
		t.Errorf("unknown-key signature = %+v, want present+unverified", s)
	}
}

func TestTagSignature(t *testing.T) {
	dir, _, _, pub := sigFixture(t)
	signers := filepath.Join(t.TempDir(), "allowed_signers")
	if err := os.WriteFile(signers, []byte("* "+pub+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitAt(t, dir, "2026-01-03T10:00:00Z", "tag", "-s", "-m", "signed tag", "v1.0.0")
	runGitAt(t, dir, "2026-01-03T10:00:00Z", "tag", "-a", "-m", "plain tag", "--no-sign", "v1.0.1")
	runGitAt(t, dir, "2026-01-03T10:00:00Z", "tag", "v1.0.2") // lightweight

	repo, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := repo.TagSignature(signers, "v1.0.0")
	if err != nil || !sig.Present || !sig.Verified || !strings.HasPrefix(sig.Fingerprint, "SHA256:") {
		t.Errorf("signed tag = %+v err=%v, want present+verified+fingerprint", sig, err)
	}
	sig, err = repo.TagSignature(signers, "v1.0.1")
	if err != nil || sig.Present {
		t.Errorf("plain annotated tag = %+v err=%v, want absent", sig, err)
	}
	sig, err = repo.TagSignature(signers, "v1.0.2")
	if err != nil || sig.Present {
		t.Errorf("lightweight tag = %+v err=%v, want absent", sig, err)
	}
}
