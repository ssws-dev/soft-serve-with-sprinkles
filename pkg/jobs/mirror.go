package jobs

import (
	"context"
	"crypto/sha256"
	"fmt"
	"runtime"
	"strings"
	stdsync "sync"

	"charm.land/log/v2"
	"ssws.dev/soft/git"
	"ssws.dev/soft/pkg/backend"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	gitpkg "ssws.dev/soft/pkg/git"
	"ssws.dev/soft/pkg/lfs"
	"ssws.dev/soft/pkg/ssrf"
	"ssws.dev/soft/pkg/store"
	"ssws.dev/soft/pkg/sync"
)

func init() {
	Register("mirror-pull", mirrorPull{})
}

type mirrorPull struct{}

// validateMirrorRemotes validates every remote configured on a mirror
// repository against address ranges and the operator's ssh host policy, and
// returns them so the caller can render the git environment that must be
// applied to the sync commands.
//
// `git remote update` fetches from all remotes, not just origin, so every one
// of them has to pass. Any failure to read or validate skips the sync: a
// remote that cannot be checked is not one to fetch from.
func validateMirrorRemotes(r *git.Repository, policy ssrf.GitRemotePolicy) ([]ssrf.ValidatedGitRemote, error) {
	cfg, err := r.Config()
	if err != nil {
		return nil, fmt.Errorf("reading git config: %w", err)
	}

	var remotes []ssrf.ValidatedGitRemote
	for _, sub := range cfg.Section("remote").Subsections {
		url := sub.Option("url")
		if url == "" {
			continue
		}

		v, err := ssrf.ValidateGitRemote(url, policy)
		if err != nil {
			return nil, fmt.Errorf("remote %q: %w", sub.Name, err)
		}
		remotes = append(remotes, v)
	}

	if len(remotes) == 0 {
		return nil, fmt.Errorf("no remote url configured")
	}

	return remotes, nil
}

// scanned remembers, per mirror, the state of its refs at the last LFS scan
// that succeeded. It lives in memory: after a restart every LFS mirror is
// scanned once more, which also retries objects a previous run failed on.
type scanned struct {
	mu    stdsync.Mutex
	state map[string]string
}

var lfsScanned = &scanned{state: map[string]string{}}

func (s *scanned) done(repo, state string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return state != "" && s.state[repo] == state
}

func (s *scanned) record(repo, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state[repo] = state
}

// refState is a digest of every ref in the repository and what it points
// at. It changes exactly when a ref is added, removed or moved.
func refState(ctx context.Context, path string) (string, error) {
	out, err := git.NewCommand("for-each-ref", "--format=%(objectname) %(refname)").
		WithContext(ctx).RunInDir(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(out)), nil
}

// Spec derives the spec used for pull mirrors and implements Runner.
func (m mirrorPull) Spec(ctx context.Context) string {
	cfg := config.FromContext(ctx)
	if cfg.Jobs.MirrorPull != "" {
		return cfg.Jobs.MirrorPull
	}
	return "@every 10m"
}

// Func runs the (pull) mirror job task and implements Runner.
func (m mirrorPull) Func(ctx context.Context) func() {
	cfg := config.FromContext(ctx)
	logger := log.FromContext(ctx).WithPrefix("jobs.mirror")
	b := backend.FromContext(ctx)
	dbx := db.FromContext(ctx)
	datastore := store.FromContext(ctx)
	return func() {
		// The same guards that protect imports protect syncs, and the same
		// too-old git ignores them.
		if reason := b.ImportsDisabledReason(); reason != "" {
			logger.Warn("skipping mirror sync", "reason", reason)
			return
		}

		repos, err := b.Repositories(ctx)
		if err != nil {
			logger.Error("error getting repositories", "err", err)
			return
		}

		// Divide the work up among the number of CPUs.
		wq := sync.NewWorkPool(ctx, runtime.GOMAXPROCS(0),
			sync.WithWorkPoolLogger(logger.Errorf),
		)

		logger.Debug("updating mirror repos")
		for _, repo := range repos {
			if repo.IsMirror() {
				r, err := repo.Open()
				if err != nil {
					logger.Error("error opening repository", "repo", repo.Name(), "err", err)
					continue
				}

				name := repo.Name()
				wq.Add(name, func() {
					repo := repo

					// Re-validate every configured remote before syncing.
					// `remote update` touches all of them, and a remote may
					// predate the import-time guard or have been written out
					// of band. Validation failure skips the repo entirely.
					// No user acts here, so the owner stands in for the
					// importer. An owner that cannot be looked up gets the
					// policy of nobody, which refuses ssh without an
					// allowlist.
					owner, err := b.UserByID(ctx, repo.UserID())
					if err != nil {
						logger.Warn("mirror owner not found, treating as unprivileged", "repo", name, "err", err)
						owner = nil
					}
					policy := backend.RemotePolicy(cfg, owner)

					remotes, err := validateMirrorRemotes(r, policy)
					if err != nil {
						logger.Warn("skipping mirror sync, remote failed validation", "repo", name, "err", err)
						return
					}

					syncEnv := backend.RemoteGitEnv(cfg, remotes...)

					cmds := []string{
						"fetch --prune",         // fetch prune before updating remote
						"remote update --prune", // update remote and prune remote refs
					}

					for _, c := range cmds {
						// Housekeeping after the fetch stays in the
						// foreground, so nothing is left for PID 1.
						args := append(append([]string{}, gitpkg.NoDetachArgs...), strings.Split(c, " ")...)
						cmd := git.NewCommand(args...).WithContext(ctx).WithTimeout(-1)
						cmd.AddEnvs(syncEnv...)

						if _, err := cmd.RunInDir(r.Path); err != nil {
							logger.Error("error running git remote update", "repo", name, "err", err)
						}
					}

					if cfg.LFS.Enabled {
						rcfg, err := r.Config()
						if err != nil {
							logger.Error("error getting git config", "repo", name, "err", err)
							return
						}

						lfsEndpoint := rcfg.Section("lfs").Option("url")
						if lfsEndpoint == "" {
							// If there is no LFS url defined, means the repo
							// doesn't use LFS and we can skip it.
							return
						}

						// The endpoint is stored in the repo config and may
						// predate validation, so check it before dialing.
						if _, err := ssrf.ValidateGitRemote(lfsEndpoint, policy); err != nil {
							logger.Warn("skipping lfs sync, endpoint failed validation", "repo", name, "err", err)
							return
						}

						ep, err := lfs.NewEndpoint(lfsEndpoint)
						if err != nil {
							logger.Error("error creating LFS endpoint", "repo", name, "err", err)
							return
						}

						client := lfs.NewClient(ep)
						if client == nil {
							logger.Errorf("failed to create lfs client: unsupported endpoint %s", lfsEndpoint)
							return
						}

						// Looking for LFS pointers walks the whole history,
						// which on a large repository takes a core for
						// minutes. Once that has succeeded for a set of refs
						// there is nothing new to find until a ref moves.
						state, stateErr := refState(ctx, r.Path)
						if stateErr == nil && lfsScanned.done(name, state) {
							logger.Debug("lfs scan skipped, no ref changed since the last one", "repo", name)
							return
						}

						if err := backend.StoreRepoMissingLFSObjects(ctx, repo, dbx, datastore, client); err != nil {
							logger.Error("failed to store missing lfs objects", "err", err, "path", r.Path)
							return
						}
						if stateErr == nil {
							lfsScanned.record(name, state)
						}
					}
				})
			}
		}

		wq.Run()
	}
}
