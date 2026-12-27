// Command sprinkle-runner is a CI runner sidecar for Soft Serve: it receives
// push triggers (from a post-receive hook or a Soft Serve webhook) and runs
// the pushed repo's .github/workflows with nektos/act in Docker.
//
// It is a standalone binary — it talks to Soft Serve only over git-over-HTTP
// and (in a follow-up) the commit-statuses API. See ci.md and
// forge-parity.md § CI/CD v2.
//
// Every flag falls back to an environment variable:
//
//	sprinkle-runner \
//	  -clone-url http://localhost:23232/{repo}.git \
//	  -clone-token ss_... \
//	  -trigger-secret shhh \
//	  -act-flags '--pull=false'
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ssws.dev/soft/cmd/sprinkle-runner/internal/runner"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envOrInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envOrBool(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func defaultWorkdir() string {
	if s := os.Getenv("XDG_STATE_HOME"); s != "" {
		return filepath.Join(s, "sprinkle-runner")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "state", "sprinkle-runner")
	}
	return "sprinkle-runner-data"
}

func main() {
	var (
		listen        = flag.String("listen", envOr("SPRINKLE_LISTEN", ":8977"), "HTTP listen address")
		cloneURL      = flag.String("clone-url", envOr("SPRINKLE_CLONE_URL", ""), "clone URL template with {repo}, e.g. http://localhost:23232/{repo}.git")
		cloneToken    = flag.String("clone-token", envOr("SPRINKLE_CLONE_TOKEN", ""), "Soft Serve access token for cloning private repos")
		triggerSecret = flag.String("trigger-secret", envOr("SPRINKLE_TRIGGER_SECRET", ""), "shared secret for POST /trigger (empty disables)")
		webhookSecret = flag.String("webhook-secret", envOr("SPRINKLE_WEBHOOK_SECRET", ""), "HMAC secret for POST /webhook (empty disables)")
		workdir       = flag.String("workdir", envOr("SPRINKLE_WORKDIR", defaultWorkdir()), "directory for run logs and results")
		concurrency   = flag.Int("concurrency", envOrInt("SPRINKLE_CONCURRENCY", 2), "parallel act runs")
		queueSize     = flag.Int("queue", envOrInt("SPRINKLE_QUEUE", 64), "pending-job queue bound")
		keepRuns      = flag.Int("keep", envOrInt("SPRINKLE_KEEP", 20), "run dirs retained per repo")
		allow         = flag.String("allow", envOr("SPRINKLE_ALLOW", ""), "comma-separated repo allowlist (empty allows all)")
		artifacts     = flag.Bool("artifacts", envOrBool("SPRINKLE_ARTIFACTS", false), "keep files uploaded with actions/upload-artifact in the run dir and link them from the run page")
		artifactAddr  = flag.String("artifact-addr", envOr("SPRINKLE_ARTIFACT_ADDR", ""), "address act's artifact server binds and advertises to job containers (default: act's choice, the host's outbound IP)")
		lockDir       = flag.String("lock-dir", envOr("SPRINKLE_LOCK_DIR", ""), "directory for workflow-name locks; runners sharing a Docker daemon must share it (default <workdir>/locks)")
		actBin        = flag.String("act", envOr("SPRINKLE_ACT", "act"), "act binary")
		actImage      = flag.String("act-image", envOr("SPRINKLE_ACT_IMAGE", "ghcr.io/catthehacker/ubuntu:act-latest"), "runner image for ubuntu-latest")
		actFlags      = flag.String("act-flags", envOr("SPRINKLE_ACT_FLAGS", ""), "extra act flags, space-separated (e.g. --pull=false)")
		apiURL        = flag.String("api-url", envOr("SPRINKLE_API_URL", ""), "Soft Serve base URL for commit-status reporting (empty disables)")
		statusToken   = flag.String("status-token", envOr("SPRINKLE_STATUS_TOKEN", ""), "write-access token for statuses (defaults to -clone-token)")
		publicURL     = flag.String("public-url", envOr("SPRINKLE_PUBLIC_URL", ""), "this runner's reachable base URL, used as status target_url")
		grantSecret   = flag.String("grant-secret", envOr("SPRINKLE_GRANT_SECRET", ""), "secret shared with the forge (statuses.grant_secret) for run grants, which let readers of a private repo see its runs")
		runsPublic    = flag.Bool("runs-public", envOrBool("SPRINKLE_RUNS_PUBLIC", false), "show every run, log and artifact to anyone who can reach the listener, without asking the forge")
	)
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	if *cloneURL == "" || !strings.Contains(*cloneURL, "{repo}") {
		logger.Error("-clone-url is required and must contain {repo}")
		os.Exit(2)
	}
	if *triggerSecret == "" && *webhookSecret == "" {
		logger.Error("no trigger path configured: set -trigger-secret and/or -webhook-secret")
		os.Exit(2)
	}
	if err := os.MkdirAll(filepath.Join(*workdir, "tmp"), 0o755); err != nil {
		logger.Error("create workdir", "err", err)
		os.Exit(1)
	}

	var allowlist []string
	if *allow != "" {
		for _, repo := range strings.Split(*allow, ",") {
			if repo = strings.TrimSpace(repo); repo != "" {
				allowlist = append(allowlist, repo)
			}
		}
	}

	if *lockDir == "" {
		*lockDir = filepath.Join(*workdir, "locks")
	}
	exec := &runner.ActExecutor{
		CloneURL:     *cloneURL,
		CloneToken:   *cloneToken,
		ActBin:       *actBin,
		ActImage:     *actImage,
		ExtraFlags:   strings.Fields(*actFlags),
		ArtifactAddr: *artifactAddr,
		TmpDir:       filepath.Join(*workdir, "tmp"),
		LockDir:      *lockDir,
	}
	// Changes in progress in Jujutsu come from the jj companion, which the
	// forge passes through under its own address. The token has to be one
	// that may push: the one statuses are posted with.
	if *apiURL != "" {
		exec.JJURL = *apiURL
		exec.JJToken = *statusToken
		if exec.JJToken == "" {
			exec.JJToken = *cloneToken
		}
	}
	var reporter runner.Reporter = runner.NopReporter{}
	if *apiURL != "" {
		token := *statusToken
		if token == "" {
			token = *cloneToken
		}
		if token == "" {
			logger.Error("-api-url set but no -status-token or -clone-token to authenticate with")
			os.Exit(2)
		}
		reporter = &runner.StatusReporter{
			APIURL:    *apiURL,
			Token:     token,
			PublicURL: *publicURL,
			Logger:    logger,
		}
	}

	run := runner.New(runner.Config{
		Workdir:     *workdir,
		Concurrency: *concurrency,
		QueueSize:   *queueSize,
		KeepRuns:    *keepRuns,
		Artifacts:   *artifacts,
		Allowlist:   allowlist,
	}, exec, reporter, logger)
	if sr, ok := reporter.(*runner.StatusReporter); ok {
		// A run that uploaded a preview says so when it reports a change in
		// progress.
		sr.HasPreview = run.HasPreview
	}

	switch {
	case *runsPublic:
		logger.Warn("-runs-public: every run, log and artifact is shown to anyone who can reach the listener")
	case *apiURL == "":
		logger.Warn("run pages show nothing: without -api-url the runner cannot ask the forge who may read a repo (or pass -runs-public)")
	case *grantSecret == "":
		logger.Warn("no -grant-secret: only runs of repos anyone can read are shown; runs of private repos are hidden")
	}

	srv := &runner.Server{
		Runner: run,
		Access: &runner.Access{
			Public:        *runsPublic,
			Secret:        *grantSecret,
			ForgeURL:      *apiURL,
			SecureCookies: strings.HasPrefix(*publicURL, "https://"),
		},
		TriggerSecret: *triggerSecret,
		WebhookSecret: *webhookSecret,
		Logger:        logger,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if n := run.RecoverAbandoned(ctx); n > 0 {
		logger.Warn("closed runs a previous process left unfinished", "runs", n)
	}
	run.Start(ctx)

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		logger.Info("sprinkle-runner listening", "addr", *listen,
			"workdir", *workdir, "concurrency", *concurrency, "repos", len(allowlist),
			"artifacts", *artifacts)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down: waiting for in-flight runs")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	httpSrv.Shutdown(shutdownCtx) //nolint:errcheck
	run.Close()
}
