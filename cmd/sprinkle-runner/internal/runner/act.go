package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ActExecutor executes a job with nektos/act: shallow-fetch the repo at the
// pushed SHA, then run the repo's .github/workflows in Docker.
type ActExecutor struct {
	// CloneURL is a template containing {repo}, e.g.
	// "http://localhost:23232/{repo}.git".
	CloneURL string
	// CloneToken, when set, is injected as the URL's username — Soft Serve
	// accepts an access token as the basic-auth user for git-over-HTTP.
	CloneToken string
	// ActBin is the act binary (default "act").
	ActBin string
	// ActImage maps ubuntu-latest; always passed via -P, since without an
	// actrc act's first run wants an interactive prompt and hangs headless.
	ActImage string
	// ExtraFlags are appended to the act command line (e.g. --pull=false).
	ExtraFlags []string
	// TmpDir hosts per-run scratch checkouts (default os.TempDir()).
	TmpDir string
}

func (e *ActExecutor) cloneURL(repo string) (string, error) {
	if !strings.Contains(e.CloneURL, "{repo}") {
		return "", fmt.Errorf("clone URL template %q has no {repo} placeholder", e.CloneURL)
	}
	raw := strings.ReplaceAll(e.CloneURL, "{repo}", repo)
	if e.CloneToken == "" {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse clone URL: %w", err)
	}
	u.User = url.User(e.CloneToken)
	return u.String(), nil
}

// Execute implements Executor. The returned exit code is act's (non-zero when
// a workflow fails); err means the run itself couldn't happen.
func (e *ActExecutor) Execute(ctx context.Context, job Job, logw io.Writer) (int, error) {
	cloneURL, err := e.cloneURL(job.Repo)
	if err != nil {
		return 0, err
	}

	work, err := os.MkdirTemp(e.TmpDir, "sprinkle-run-")
	if err != nil {
		return 0, fmt.Errorf("scratch dir: %w", err)
	}
	defer os.RemoveAll(work) //nolint:errcheck

	src := filepath.Join(work, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		return 0, err
	}

	git := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = src
		cmd.Stdout = logw
		cmd.Stderr = logw
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		return cmd.Run()
	}

	if err := git("init", "-q"); err != nil {
		return 0, fmt.Errorf("git init: %w", err)
	}
	if err := git("remote", "add", "origin", cloneURL); err != nil {
		return 0, fmt.Errorf("git remote add: %w", err)
	}
	// The pushed SHA is normally the advertised tip, so fetching it directly
	// works and stays shallow. If a later push superseded it, fall back to
	// fetching the ref with history and picking the SHA out of that.
	if err := git("fetch", "-q", "--depth", "1", "origin", job.SHA); err != nil {
		fmt.Fprintf(logw, "sprinkle-runner: direct SHA fetch failed, fetching %s\n", job.Ref)
		if err := git("fetch", "-q", "--depth", "100", "origin", job.Ref); err != nil {
			return 0, fmt.Errorf("git fetch %s: %w", job.Ref, err)
		}
	}
	if err := git("-c", "advice.detachedHead=false", "checkout", "-q", "--detach", job.SHA); err != nil {
		return 0, fmt.Errorf("git checkout %s: %w", job.SHA, err)
	}

	// Most repos have no workflows — succeed quietly without touching Docker.
	if matches, _ := filepath.Glob(filepath.Join(src, ".github", "workflows", "*.y*ml")); len(matches) == 0 {
		fmt.Fprintf(logw, "sprinkle-runner: %s@%s has no workflows, skipping\n", job.Repo, job.SHA[:8])
		return 0, nil
	}

	payload, err := job.EventPayload()
	if err != nil {
		return 0, err
	}
	eventPath := filepath.Join(work, "event.json")
	if err := os.WriteFile(eventPath, payload, 0o644); err != nil {
		return 0, err
	}

	bin := e.ActBin
	if bin == "" {
		bin = "act"
	}
	args := []string{
		"push",
		"-e", eventPath,
		"-P", "ubuntu-latest=" + e.ActImage,
		// act otherwise derives github.repository from the clone's origin,
		// leaking the server URL (and token) into the job.
		"--env", "GITHUB_REPOSITORY=" + job.Repo,
	}
	args = append(args, e.ExtraFlags...)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = src
	cmd.Stdout = logw
	cmd.Stderr = logw
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		return 0, fmt.Errorf("run act: %w", err)
	}
	return 0, nil
}
