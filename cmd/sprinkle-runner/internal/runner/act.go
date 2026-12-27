package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
	// ArtifactAddr is the address act's artifact server binds and advertises
	// to job containers. Empty leaves act's default (the host's outbound IP).
	// Only used for runs that have an artifact dir.
	ArtifactAddr string
	// LockDir holds the workflow-name locks (see namelock.go). Runners that
	// share a Docker daemon must share this directory. Empty means
	// TmpDir/locks, which covers this process only.
	LockDir string
	// JJURL is the base URL the jj companion answers under, normally the
	// forge's own, and JJToken a forge token that may push to the repos
	// being built. Both are needed to run a job whose Source is "jj".
	JJURL, JJToken string
}

// bundleLimit bounds the bundle of a change in progress.
const bundleLimit = 2 << 30

// fetchBundle downloads the bundle of job's commit from the jj companion
// into file.
func (e *ActExecutor) fetchBundle(ctx context.Context, job Job, file string) error {
	if e.JJURL == "" || e.JJToken == "" {
		return errors.New("this runner is not set up for changes in progress (-api-url and a token)")
	}
	u := strings.TrimRight(e.JJURL, "/") + "/jj/v1/repos/" + job.Repo + "/wip/" + job.SHA + "/bundle"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+e.JJToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		// The error text of a failed request holds the URL, not the token.
		return fmt.Errorf("fetch bundle: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch bundle: the jj companion answered %d", resp.StatusCode)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, bundleLimit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("fetch bundle: %w", err)
	}
	if n > bundleLimit {
		return errors.New("fetch bundle: larger than this runner accepts")
	}
	return nil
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

// checkoutWorkspace populates src with the repo at job.SHA, shallow where it
// can be, and leaves a real ref behind for act to copy. A non-empty bundle
// is a Git bundle file that holds the commit: it is used in place of the
// fetch from origin.
func checkoutWorkspace(ctx context.Context, src, cloneURL, bundle string, job Job, logw io.Writer) error {
	git := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = src
		cmd.Stdout = logw
		cmd.Stderr = logw
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		return cmd.Run()
	}

	if err := git("init", "-q"); err != nil {
		return fmt.Errorf("git init: %w", err)
	}
	if err := git("remote", "add", "origin", cloneURL); err != nil {
		return fmt.Errorf("git remote add: %w", err)
	}
	// The pushed SHA is normally the advertised tip, so fetching it directly
	// works and stays shallow. If a later push superseded it, fall back to
	// fetching the ref with history and picking the SHA out of that.
	if bundle != "" {
		// Whatever refs the bundle names land outside refs/heads, and the
		// commit asked for has to be among what they bring.
		if err := git("fetch", "-q", bundle, "+refs/*:refs/bundle/*"); err != nil {
			return fmt.Errorf("git fetch from the bundle: %w", err)
		}
		if err := git("cat-file", "-e", job.SHA+"^{commit}"); err != nil {
			return fmt.Errorf("the bundle does not hold %s", job.SHA)
		}
	} else if err := git("fetch", "-q", "--depth", "1", "origin", job.SHA); err != nil {
		fmt.Fprintf(logw, "sprinkle-runner: direct SHA fetch failed, fetching %s\n", job.Ref)
		if err := git("fetch", "-q", "--depth", "100", "origin", job.Ref); err != nil {
			return fmt.Errorf("git fetch %s: %w", job.Ref, err)
		}
	}
	// Fetching a bare SHA writes no ref, so refs/ ends up holding nothing but
	// the empty heads/ and tags/ directories git created. act copies the
	// workspace into the container by walking files, which skips empty
	// directories, so refs/ never arrives and git inside the container rejects
	// the tree with "not a git repository". That surfaced far from its cause:
	// `go build` could not stamp VCS info and reported only "error obtaining
	// VCS status: exit status 128". Materialising the pushed ref puts a real
	// file under refs/ and keeps the whole directory in the copy.
	if err := git("update-ref", job.Ref, job.SHA); err != nil {
		return fmt.Errorf("git update-ref %s: %w", job.Ref, err)
	}
	// Check out the branch itself where there is one, so HEAD is attached and
	// act can name the ref, matching what a GitHub runner would see.
	if branch, ok := strings.CutPrefix(job.Ref, "refs/heads/"); ok {
		if err := git("checkout", "-q", branch); err != nil {
			return fmt.Errorf("git checkout %s: %w", branch, err)
		}
	} else if err := git("-c", "advice.detachedHead=false", "checkout", "-q", "--detach", job.SHA); err != nil {
		return fmt.Errorf("git checkout %s: %w", job.SHA, err)
	}
	return nil
}

// artifactArgs returns the act flags that start its artifact server for one
// run, storing uploads in dir. Each run gets its own port: act's default is
// fixed, and runs of different repos overlap.
func (e *ActExecutor) artifactArgs(dir string) ([]string, error) {
	port, err := freePort()
	if err != nil {
		return nil, fmt.Errorf("pick artifact server port: %w", err)
	}
	args := []string{
		"--artifact-server-path", dir,
		"--artifact-server-port", strconv.Itoa(port),
	}
	if e.ArtifactAddr != "" {
		args = append(args, "--artifact-server-addr", e.ArtifactAddr)
	}
	return args, nil
}

// freePort asks the kernel for an unused TCP port. The listener is closed
// before act binds it, so another process could take it in between; act then
// fails to start and the run reports an error rather than a wrong result.
func freePort() (int, error) {
	l, err := net.Listen("tcp", ":0")
	if err != nil {
		return 0, err
	}
	defer l.Close() //nolint:errcheck
	return l.Addr().(*net.TCPAddr).Port, nil
}

// Execute implements Executor. The returned exit code is act's (non-zero when
// a workflow fails); err means the run itself couldn't happen.
func (e *ActExecutor) Execute(ctx context.Context, job Job, env RunEnv, logw io.Writer) (int, error) {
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

	var bundle string
	if job.Source == SourceJJ {
		bundle = filepath.Join(work, "change.bundle")
		if err := e.fetchBundle(ctx, job, bundle); err != nil {
			return 0, err
		}
	}
	if err := checkoutWorkspace(ctx, src, cloneURL, bundle, job, logw); err != nil {
		return 0, err
	}

	// Most repos have no workflows — succeed quietly without touching Docker.
	if matches, _ := filepath.Glob(filepath.Join(src, ".github", "workflows", "*.y*ml")); len(matches) == 0 {
		fmt.Fprintf(logw, "sprinkle-runner: %s@%s has no workflows, skipping\n", job.Repo, job.SHA[:8])
		return 0, nil
	}

	names, err := workflowNames(filepath.Join(src, ".github", "workflows"))
	if err != nil {
		return 0, err
	}
	lockDir := e.LockDir
	if lockDir == "" {
		tmp := e.TmpDir
		if tmp == "" {
			tmp = os.TempDir()
		}
		lockDir = filepath.Join(tmp, "locks")
	}
	unlock, err := lockWorkflowNames(ctx, lockDir, names, logw)
	if err != nil {
		return 0, err
	}
	defer unlock()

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
	if env.ArtifactDir != "" {
		artifactArgs, err := e.artifactArgs(env.ArtifactDir)
		if err != nil {
			// A run without artifacts beats no run.
			fmt.Fprintf(logw, "sprinkle-runner: artifacts disabled for this run: %v\n", err)
		} else {
			args = append(args, artifactArgs...)
		}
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
