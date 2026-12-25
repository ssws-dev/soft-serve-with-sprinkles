package serve

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"

	"charm.land/log/v2"

	"charm.land/ssh"
	"golang.org/x/sync/errgroup"
	"ssws.dev/soft/pkg/access"
	"ssws.dev/soft/pkg/backend"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/cron"
	"ssws.dev/soft/pkg/daemon"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/jobs"
	"ssws.dev/soft/pkg/proto"
	sshsrv "ssws.dev/soft/pkg/ssh"
	"ssws.dev/soft/pkg/stats"
	"ssws.dev/soft/pkg/utils"
	"ssws.dev/soft/pkg/web"
)

// Server is the Soft Serve server.
type Server struct {
	SSHServer   *sshsrv.SSHServer
	GitDaemon   *daemon.GitDaemon
	HTTPServer  *web.HTTPServer
	StatsServer *stats.StatsServer
	CertLoader  *CertReloader
	Cron        *cron.Scheduler
	Config      *config.Config
	Backend     *backend.Backend
	DB          *db.DB

	logger *log.Logger
	ctx    context.Context
}

// NewServer returns a new *Server configured to serve Soft Serve. The SSH
// server key-pair will be created if none exists.
// It expects a context with *backend.Backend, *db.DB, *log.Logger, and
// *config.Config attached.
func NewServer(ctx context.Context) (*Server, error) {
	var err error
	cfg := config.FromContext(ctx)
	be := backend.FromContext(ctx)
	db := db.FromContext(ctx)
	logger := log.FromContext(ctx).WithPrefix("server")
	srv := &Server{
		Config:  cfg,
		Backend: be,
		DB:      db,
		logger:  log.FromContext(ctx).WithPrefix("server"),
		ctx:     ctx,
	}

	// Add cron jobs.
	sched := cron.NewScheduler(ctx)
	for n, j := range jobs.List() {
		id, err := sched.AddFunc(j.Runner.Spec(ctx), j.Runner.Func(ctx))
		if err != nil {
			logger.Warn("error adding cron job", "job", n, "err", err)
		}

		j.ID = id
	}

	srv.Cron = sched

	ensureDefaultRepo(ctx, cfg, be, logger)

	srv.SSHServer, err = sshsrv.NewSSHServer(ctx)
	if err != nil {
		return nil, fmt.Errorf("create ssh server: %w", err)
	}

	srv.GitDaemon, err = daemon.NewGitDaemon(ctx)
	if err != nil {
		return nil, fmt.Errorf("create git daemon: %w", err)
	}

	srv.HTTPServer, err = web.NewHTTPServer(ctx)
	if err != nil {
		return nil, fmt.Errorf("create http server: %w", err)
	}

	srv.StatsServer, err = stats.NewStatsServer(ctx)
	if err != nil {
		return nil, fmt.Errorf("create stats server: %w", err)
	}

	if cfg.HTTP.TLSKeyPath != "" && cfg.HTTP.TLSCertPath != "" {
		srv.CertLoader, err = NewCertReloader(cfg.HTTP.TLSCertPath, cfg.HTTP.TLSKeyPath, logger)
		if err != nil {
			return nil, fmt.Errorf("create cert reloader: %w", err)
		}

		srv.HTTPServer.SetTLSConfig(&tls.Config{
			GetCertificate: srv.CertLoader.GetCertificateFunc(),
		})
	}

	warnIfAnonAdminAccess(ctx, be, logger)

	// The backend decides this on its own; surface it once at startup so the
	// operator does not learn about it from the first failed import.
	if reason := be.ImportsDisabledReason(); reason != "" {
		logger.Error("imports and mirror syncs are disabled", "reason", reason)
	}

	return srv, nil
}

// warnIfAnonAdminAccess logs a loud warning if the server's effective,
// post-override settings grant unauthenticated (keyless) connections admin
// access. This checks effective runtime state via the backend, not just the
// new config-override fields, since the same risk exists whether the
// dangerous combination came from config or was set via `ssh soft settings`
// on a previous run.
func warnIfAnonAdminAccess(ctx context.Context, be *backend.Backend, logger *log.Logger) {
	if !be.AllowKeyless(ctx) || be.AnonAccess(ctx) < access.AdminAccess {
		return
	}

	logger.Warn("################################################################")
	logger.Warn("# WARNING: anonymous keyless connections have ADMIN access.    #")
	logger.Warn("# Anyone who can reach this server has full control, no auth.  #")
	logger.Warn("# This is intended for local/dev use only. Do not expose this  #")
	logger.Warn("# server to an untrusted network.                              #")
	logger.Warn("################################################################")
}

// ensureDefaultRepo creates the repo named by cfg.DefaultRepo if it does not
// already exist. It never fails startup: it logs invalid names and creation
// errors, then returns.
func ensureDefaultRepo(ctx context.Context, cfg *config.Config, be *backend.Backend, logger *log.Logger) {
	if cfg.DefaultRepo == "" {
		return
	}

	name := utils.SanitizeRepo(cfg.DefaultRepo)
	if err := utils.ValidateRepo(name); err != nil {
		logger.Warn("invalid default_repo, skipping", "name", cfg.DefaultRepo, "err", err)
		return
	}

	if _, err := be.Repository(ctx, name); err == nil {
		return
	} else if !errors.Is(err, proto.ErrRepoNotFound) {
		logger.Warn("failed to look up default repo", "name", name, "err", err)
		return
	}

	// The migration always inserts a user at ID 1. The repos table requires
	// a non-null owner, so we attribute the repo to that account.
	owner, err := be.UserByID(ctx, 1)
	if err != nil {
		logger.Warn("failed to look up default repo owner, skipping", "name", name, "err", err)
		return
	}

	switch _, err := be.CreateRepository(ctx, name, owner, proto.RepositoryOptions{}); {
	case errors.Is(err, proto.ErrRepoExist):
		logger.Warn("default repo directory exists without a database row, skipping", "name", name)
	case err != nil:
		logger.Warn("failed to create default repo", "name", name, "err", err)
	default:
		logger.Info("created default repo", "name", name)
	}
}

// ReloadCertificates reloads the TLS certificates for the HTTP server.
func (s *Server) ReloadCertificates() error {
	if s.CertLoader == nil {
		return nil
	}
	return s.CertLoader.Reload()
}

// Start starts every enabled listener and blocks until they have all
// stopped. A listener that fails, typically because its address is already
// in use, is fatal: Start closes the others and returns an error naming the
// listener and its address, where it used to keep serving without it.
func (s *Server) Start() error {
	type listener struct {
		name    string
		addr    string
		enabled bool
		serve   func() error
		closed  error
	}
	listeners := []listener{
		{"SSH server", s.Config.SSH.ListenAddr, s.Config.SSH.Enabled, s.SSHServer.ListenAndServe, ssh.ErrServerClosed},
		{"Git daemon", s.Config.Git.ListenAddr, s.Config.Git.Enabled, s.GitDaemon.ListenAndServe, daemon.ErrServerClosed},
		{"HTTP server", s.Config.HTTP.ListenAddr, s.Config.HTTP.Enabled, s.HTTPServer.ListenAndServe, http.ErrServerClosed},
		{"Stats server", s.Config.Stats.ListenAddr, s.Config.Stats.Enabled, s.StatsServer.ListenAndServe, http.ErrServerClosed},
	}

	results := make(chan error, len(listeners))
	started := 0
	for _, l := range listeners {
		if !l.enabled {
			continue
		}
		started++
		go func() {
			s.logger.Print("Starting "+l.name, "addr", l.addr)
			if err := l.serve(); err != nil && !errors.Is(err, l.closed) {
				results <- fmt.Errorf("%s on %s: %w", l.name, l.addr, err)
				return
			}
			results <- nil
		}()
	}

	s.Cron.Start()

	for ; started > 0; started-- {
		if err := <-results; err != nil {
			// Do not wait for the rest: they would serve forever.
			s.Close() //nolint:errcheck,gosec
			return err
		}
	}
	return nil
}

// Shutdown lets the server gracefully shutdown.
func (s *Server) Shutdown(ctx context.Context) error {
	errg, ctx := errgroup.WithContext(ctx)
	errg.Go(func() error {
		return s.GitDaemon.Shutdown(ctx)
	})
	errg.Go(func() error {
		return s.HTTPServer.Shutdown(ctx)
	})
	errg.Go(func() error {
		return s.SSHServer.Shutdown(ctx)
	})
	errg.Go(func() error {
		return s.StatsServer.Shutdown(ctx)
	})
	errg.Go(func() error {
		for _, j := range jobs.List() {
			s.Cron.Remove(j.ID)
		}
		s.Cron.Stop()
		return nil
	})
	// defer s.DB.Close() // nolint: errcheck
	return errg.Wait()
}

// Close closes the SSH server.
func (s *Server) Close() error {
	var errg errgroup.Group
	errg.Go(s.GitDaemon.Close)
	errg.Go(s.HTTPServer.Close)
	errg.Go(s.SSHServer.Close)
	errg.Go(s.StatsServer.Close)
	errg.Go(func() error {
		s.Cron.Stop()
		return nil
	})
	// defer s.DB.Close() // nolint: errcheck
	return errg.Wait()
}
