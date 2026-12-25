package backend

import (
	"context"
	"time"

	"ssws.dev/soft/pkg/access"
	"ssws.dev/soft/pkg/cigrant"
	"ssws.dev/soft/pkg/config"
)

// RunLinker returns the function that prepares a commit status's link for
// a caller who has already been allowed to read the repository. Links that
// point at the configured runner get a short-lived grant for the repository
// attached, which is what lets the runner show the run. Links to anywhere
// else, and links for repositories anyone can read, come back untouched.
//
// The caller must have checked read access first: the grant is the proof
// of that check, and this function does not repeat it.
func (b *Backend) RunLinker(ctx context.Context, repo string) func(string) string {
	cfg := config.FromContext(ctx).Statuses
	if cfg.GrantSecret == "" || cfg.RunnerURL == "" ||
		b.AccessLevelForUser(ctx, repo, nil) >= access.ReadOnlyAccess {
		return func(target string) string { return target }
	}
	exp := time.Now().Add(cigrant.DefaultTTL)
	return func(target string) string {
		return cigrant.AddToURL(target, cfg.RunnerURL, cfg.GrantSecret, repo, exp)
	}
}
