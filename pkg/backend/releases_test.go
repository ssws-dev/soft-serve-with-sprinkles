package backend

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/db"
	"github.com/charmbracelet/soft-serve/pkg/proto"
	"github.com/charmbracelet/soft-serve/pkg/store"
	"github.com/charmbracelet/soft-serve/pkg/utils"
	"pgregory.net/rapid"
)

func writeAsset(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readAsset(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return string(b)
}

// TestReleaseDirsNeverOverlap: for two different valid repository names,
// neither releases directory is the other or lies inside it, so no tag or
// asset of one repository can be read, listed or removed through the other.
func TestReleaseDirsNeverOverlap(t *testing.T) {
	seg := rapid.SampledFrom([]string{"a", "b", "v1", "team", "x.y", "A", "releases", "git"})
	name := rapid.Custom(func(t *rapid.T) string {
		return strings.Join(rapid.SliceOfN(seg, 1, 4).Draw(t, "segs"), "/")
	})
	rapid.Check(t, func(t *rapid.T) {
		a, b := name.Draw(t, "a"), name.Draw(t, "b")
		if rapid.Bool().Draw(t, "nested") {
			b = a + "/" + b
		}
		if a == b || utils.ValidateRepo(a) != nil || utils.ValidateRepo(b) != nil {
			return
		}
		da, db := ReleasesDir("/data", a), ReleasesDir("/data", b)
		sep := string(filepath.Separator)
		if da == db || strings.HasPrefix(db, da+sep) || strings.HasPrefix(da, db+sep) {
			t.Fatalf("%q and %q overlap: %s, %s", a, b, da, db)
		}
		// An asset path of one is never inside the other's directory.
		tag, asset := seg.Draw(t, "tag"), seg.Draw(t, "asset")
		if p := filepath.Join(da, tag, asset); strings.HasPrefix(p, db+sep) {
			t.Fatalf("asset %s of %q is inside %q's directory", p, a, b)
		}
	})
}

// TestReleasesFollowTheRepository: assets are removed with their repository,
// move when it is renamed, and are never inherited by a new repository that
// takes the name. A nested repository's assets are untouched throughout.
func TestReleasesFollowTheRepository(t *testing.T) {
	be, cfg := newTestBackend(t)
	ctx := context.Background()
	owner, err := be.CreateUser(ctx, "owner", proto.UserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Renames and deletes send webhook events, which read these from ctx.
	ctx = config.WithContext(ctx, cfg)
	ctx = db.WithContext(ctx, be.db)
	ctx = store.WithContext(ctx, be.store)
	ctx = proto.WithUserContext(ctx, owner)
	for _, name := range []string{"a", "a/b"} {
		if _, err := be.CreateRepository(ctx, name, owner, proto.RepositoryOptions{Private: true}); err != nil {
			t.Fatal(err)
		}
		writeAsset(t, filepath.Join(ReleasesDir(cfg.DataPath, name), "v1"), "asset.bin", "of "+name)
	}
	asset := func(name string) string {
		return readAsset(filepath.Join(ReleasesDir(cfg.DataPath, name), "v1"), "asset.bin")
	}

	if err := be.RenameRepository(ctx, "a", "c"); err != nil {
		t.Fatal(err)
	}
	if asset("c") != "of a" || asset("a") != "" {
		t.Fatalf("rename: c=%q a=%q, want the assets to move", asset("c"), asset("a"))
	}
	if asset("a/b") != "of a/b" {
		t.Fatalf("rename of a touched a/b's assets: %q", asset("a/b"))
	}

	if err := be.DeleteRepository(ctx, "c"); err != nil {
		t.Fatal(err)
	}
	if asset("c") != "" {
		t.Fatal("delete left the repository's assets behind")
	}

	// A stale directory under a free name is not inherited.
	writeAsset(t, filepath.Join(ReleasesDir(cfg.DataPath, "c"), "v1"), "asset.bin", "stale")
	if _, err := be.CreateRepository(ctx, "c", owner, proto.RepositoryOptions{}); err != nil {
		t.Fatal(err)
	}
	if asset("c") != "" {
		t.Fatalf("new repository inherited assets: %q", asset("c"))
	}
	if asset("a/b") != "of a/b" {
		t.Fatalf("a/b's assets changed: %q", asset("a/b"))
	}
}

// TestMigrateReleases moves first-layout assets to the current layout,
// including the case the first layout got wrong: a repository and one nested
// under it whose directories overlapped.
func TestMigrateReleases(t *testing.T) {
	be, cfg := newTestBackend(t)
	ctx := context.Background()
	owner, err := be.CreateUser(ctx, "owner", proto.UserOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "a/b", "team/tool"} {
		if _, err := be.CreateRepository(ctx, name, owner, proto.RepositoryOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	old := func(parts ...string) string {
		return filepath.Join(append([]string{cfg.DataPath, "releases"}, parts...)...)
	}
	writeAsset(t, old("a", "v1"), "one.bin", "a v1")
	writeAsset(t, old("a", "b"), "two.bin", "a tag b")     // repo a, tag "b"
	writeAsset(t, old("a", "b", "v1"), "three.bin", "a/b") // repo a/b, tag v1
	writeAsset(t, old("team", "tool", "v2"), "four.bin", "tool")
	writeAsset(t, old("gone", "v1"), "five.bin", "orphan")
	writeAsset(t, old("a", "v1"), ".tmp-123", "partial upload")
	// Already migrated, and newer than its first-layout twin.
	writeAsset(t, filepath.Join(ReleasesDir(cfg.DataPath, "team/tool"), "v2"), "kept.bin", "new")

	n, err := be.MigrateReleases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Errorf("moved %d assets, want 4", n)
	}
	for _, c := range []struct{ repo, tag, name, want string }{
		{"a", "v1", "one.bin", "a v1"},
		{"a", "b", "two.bin", "a tag b"},
		{"a/b", "v1", "three.bin", "a/b"},
		{"team/tool", "v2", "four.bin", "tool"},
		{"team/tool", "v2", "kept.bin", "new"},
		{"gone", "v1", "five.bin", ""},
		{"a", "v1", ".tmp-123", ""},
	} {
		if got := readAsset(filepath.Join(ReleasesDir(cfg.DataPath, c.repo), c.tag), c.name); got != c.want {
			t.Errorf("%s %s/%s = %q, want %q", c.repo, c.tag, c.name, got, c.want)
		}
	}
	// Running it again moves nothing.
	if n, err := be.MigrateReleases(ctx); err != nil || n != 0 {
		t.Errorf("second run moved %d (err %v), want 0", n, err)
	}
}
