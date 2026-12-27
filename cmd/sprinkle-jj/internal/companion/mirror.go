package companion

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func (s *Service) mirror(repo string) string {
	sum := sha256.Sum256([]byte(repo))
	return filepath.Join(s.stateDir, "mirrors", hex.EncodeToString(sum[:8])+".git")
}

func (s *Service) git(dir string, args ...string) (string, error) {
	return s.gitAs(s.forgeToken, dir, args...)
}

func (s *Service) sawToken(user, token string) {
	s.tokenMu.Lock()
	s.tokens[user] = token
	s.tokenMu.Unlock()
}

func (s *Service) tokenOf(user string) string {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	return s.tokens[user]
}

// gitAs runs git with a forge token of the caller's choosing.
func (s *Service) gitAs(token, dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"--git-dir", dir}, args...)...)
	// The token goes in through the environment, not the command line.
	cmd.Env = append(os.Environ(), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
		"GIT_CONFIG_VALUE_0=Authorization: token "+token, "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// fetch brings the mirror's refs/heads in line with the forge and returns a
// fingerprint of them.
func (s *Service) fetch(repo string) (string, error) {
	dir := s.mirror(repo)
	if _, err := os.Stat(dir); err != nil {
		if out, err := exec.Command("git", "init", "-q", "--bare", dir).CombinedOutput(); err != nil {
			return "", fmt.Errorf("git init: %v: %s", err, out)
		}
	}
	if out, err := s.git(dir, "fetch", "-q", "--prune", s.forge+"/"+repo+".git", "+refs/heads/*:refs/heads/*"); err != nil {
		return "", fmt.Errorf("fetch: %v: %s", err, out)
	}
	out, err := s.git(dir, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads")
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(out))
	return hex.EncodeToString(sum[:8]), nil
}

// branches lists the mirror's copy of the forge's branches.
func (s *Service) branches(repo string) map[string]string {
	out, _ := s.git(s.mirror(repo), "for-each-ref", "--format=%(objectname) %(refname:lstrip=2)", "refs/heads")
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if id, name, ok := strings.Cut(line, " "); ok {
			m[name] = id
		}
	}
	return m
}

// importGit brings the mirror's Git branches into one jj repository.
func (s *Service) importGit(repo, project, jjRepo string) error {
	if s.importer != nil {
		return s.importer(repo, project, jjRepo)
	}
	return s.runImporter(repo, project, jjRepo)
}

// runImporter runs upstream's own importer, `jj server import-git`.
func (s *Service) runImporter(repo, project, jjRepo string) error {
	cmd := exec.Command(s.jj, "server", "import-git", "--git-dir", s.mirror(repo), "--server", s.upstream,
		"--project-id", project, "--repo-id", jjRepo, "--create")
	home := filepath.Join(s.stateDir, "home")
	cmd.Env = append(os.Environ(), "HOME="+home, "JJ_CONFIG="+filepath.Join(home, "config.toml"),
		"JJ_SERVER_USE_DAEMON=0", "JJ_SERVER_CLIENT_AUTH_TOKEN="+s.upToken)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("import-git: %v: %s", err, lastLine(out))
	}
	return nil
}

func lastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return lines[len(lines)-1]
}

func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
