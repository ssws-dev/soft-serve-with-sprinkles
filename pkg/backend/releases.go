package backend

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Release assets live on the filesystem, keyed by repository name:
//
//	<data>/releases/<repo>.git/<tag>/<asset>
//
// The ".git" suffix mirrors the repositories tree and is what keeps two
// repositories apart. No valid name has a ".git" segment, so the directory
// of "a" (a.git) can never contain or be contained by the directory of
// "a/b" (a/b.git). The first layout had no suffix: "a" at tag "b" and "a/b"
// shared the directory a/b, and removing one repository's assets would have
// removed the other's.
//
// Because the key is the name, the assets follow the repository: they are
// removed with it and moved when it is renamed. Otherwise a new repository
// created under a deleted one's name would serve the old one's assets.

// ReleasesDir returns the directory holding a repository's release assets.
// repo must be a canonical repository name.
func ReleasesDir(dataPath, repo string) string {
	return filepath.Join(dataPath, "releases", filepath.FromSlash(repo)+".git")
}

// removeReleases deletes a repository's release assets. Failures are logged,
// not returned: the repository itself is already gone.
func (d *Backend) removeReleases(name string) {
	if err := os.RemoveAll(ReleasesDir(d.cfg.DataPath, name)); err != nil {
		d.logger.Error("failed to remove release assets", "repo", name, "err", err)
	}
}

// moveReleases carries a repository's release assets to its new name.
func (d *Backend) moveReleases(oldName, newName string) {
	from, to := ReleasesDir(d.cfg.DataPath, oldName), ReleasesDir(d.cfg.DataPath, newName)
	if _, err := os.Stat(from); err != nil {
		return
	}
	// Whatever sits at the new name belongs to no repository: the name was
	// free a moment ago.
	if err := os.RemoveAll(to); err != nil {
		d.logger.Error("failed to clear stale release assets", "repo", newName, "err", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		d.logger.Error("failed to move release assets", "repo", oldName, "err", err)
		return
	}
	if err := os.Rename(from, to); err != nil {
		d.logger.Error("failed to move release assets", "repo", oldName, "err", err)
	}
}

// MigrateReleases moves assets stored in the first layout
// (releases/<repo>/<tag>/<asset>) into the current one. An asset's old path
// names its repository unambiguously (everything but the last two
// segments), so each file is moved on its own. Files whose repository no
// longer exists are left where they are, which the current layout never
// reads. It returns the number of assets moved and is safe to run on every
// start.
func (d *Backend) MigrateReleases(ctx context.Context) (int, error) {
	root := filepath.Join(d.cfg.DataPath, "releases")
	if _, err := os.Stat(root); err != nil {
		return 0, nil
	}
	repos, err := d.Repositories(ctx)
	if err != nil {
		return 0, err
	}
	exists := make(map[string]bool, len(repos))
	for _, r := range repos {
		exists[r.Name()] = true
	}

	moved := 0
	err = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // unreadable entries are skipped, not fatal
		}
		if e.IsDir() {
			// Anything under a ".git" directory is already in the new layout.
			if p != root && strings.HasSuffix(e.Name(), ".git") {
				return filepath.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil //nolint:nilerr
		}
		segs := strings.Split(filepath.ToSlash(rel), "/")
		if len(segs) < 3 {
			return nil
		}
		repo := strings.Join(segs[:len(segs)-2], "/")
		tag, asset := segs[len(segs)-2], segs[len(segs)-1]
		if !exists[repo] || strings.HasPrefix(asset, ".tmp-") {
			return nil
		}
		dir := filepath.Join(ReleasesDir(d.cfg.DataPath, repo), tag)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		dst := filepath.Join(dir, asset)
		if _, err := os.Lstat(dst); err == nil {
			// Already uploaded in the new layout; the newer file wins.
			return nil
		}
		if err := os.Rename(p, dst); err != nil {
			return err
		}
		moved++
		return nil
	})
	return moved, err
}
