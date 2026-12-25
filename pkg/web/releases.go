package web

// Release assets (forge-parity.md § Releases v2): files attached to an
// existing git tag, stored on the filesystem under the data path — no DB.
//
// Layout: $SOFT_SERVE_DATA_PATH/releases/<repo>/<tag>/<name>. The repo part
// is the canonical (sanitized, already-authorized) repo name and may nest
// directories like the repos tree does; tag and asset name must each be a
// single safe path segment, validated hard — rejected, never cleaned.
//
// Known gap, documented in forge-parity.md: deleting or renaming a repo does
// not touch its releases directory, so orphaned assets remain on disk under
// the old name until removed manually.

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"charm.land/log/v2"
	"github.com/charmbracelet/soft-serve/pkg/access"
	"github.com/charmbracelet/soft-serve/pkg/backend"
	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/utils"
	"github.com/gorilla/mux"
)

// assetSegmentRe accepts one safe path segment: it must start alphanumeric
// (which also excludes "..", ".hidden", and empty), and may not contain
// separators of any flavor.
var assetSegmentRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]*$`)

func validAssetSegment(s string) bool {
	return len(s) <= 255 && assetSegmentRe.MatchString(s)
}

// assetDir is the on-disk directory holding one tag's assets.
func assetDir(dataPath, repo, tag string) string {
	return filepath.Join(dataPath, "releases", filepath.FromSlash(repo), tag)
}

type assetMeta struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// listAssets returns the assets stored for a tag, name-sorted. A missing
// directory is an empty list.
func listAssets(dataPath, repo, tag string) []assetMeta {
	out := []assetMeta{}
	entries, err := os.ReadDir(assetDir(dataPath, repo, tag))
	if err != nil {
		return out
	}
	for _, e := range entries {
		// skip stray temp files and anything that isn't a valid asset
		if !e.Type().IsRegular() || !validAssetSegment(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, assetMeta{Name: e.Name(), Size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// errAssetTooLarge reports an upload over the configured cap.
var errAssetTooLarge = errors.New("asset exceeds maximum size")

// saveAsset streams body to the asset's final path atomically (temp file in
// the same directory, then rename — a re-upload of an existing name
// replaces it). Uploads over maxSize leave nothing behind and return
// errAssetTooLarge.
func saveAsset(dataPath, repo, tag, name string, body io.Reader, maxSize int64) (int64, error) {
	dir := assetDir(dataPath, repo, tag)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return 0, err
	}
	defer func() {
		tmp.Close()           //nolint:errcheck
		os.Remove(tmp.Name()) //nolint:errcheck
	}()

	n, err := io.Copy(tmp, io.LimitReader(body, maxSize+1))
	if err != nil {
		return 0, err
	}
	if n > maxSize {
		return 0, errAssetTooLarge
	}
	if err := tmp.Chmod(0o644); err != nil {
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return 0, err
	}
	return n, nil
}

// apiUploadAsset stores a release asset for an existing tag.
// PUT /api/v1/repos/{repo}/releases/{tag}/assets/{name} — write access.
func apiUploadAsset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, _ := authenticate(r, mux.Vars(r)["repo"])
	if user == nil {
		apiError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	be := backend.FromContext(ctx)
	name := utils.SanitizeRepo(mux.Vars(r)["repo"])
	al := be.AccessLevelForUser(ctx, name, user)
	// Below read access the repo's existence stays hidden, like every other
	// endpoint; readers get an honest 403.
	if !tenantAllows(r, name) || al < access.ReadOnlyAccess {
		apiError(w, http.StatusNotFound, "repository not found")
		return
	}
	rp, err := be.Repository(ctx, name)
	if err != nil {
		apiError(w, http.StatusNotFound, "repository not found")
		return
	}
	if al < access.ReadWriteAccess {
		apiError(w, http.StatusForbidden, "write access required")
		return
	}

	tag := mux.Vars(r)["tag"]
	asset := mux.Vars(r)["name"]
	if !validAssetSegment(tag) || !validAssetSegment(asset) {
		apiError(w, http.StatusBadRequest, "invalid tag or asset name")
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	if _, err := gr.Tag(tag); err != nil {
		apiError(w, http.StatusNotFound, "tag not found")
		return
	}

	cfg := config.FromContext(ctx)
	maxSize := cfg.Releases.MaxAssetSize
	if r.ContentLength > maxSize {
		apiError(w, http.StatusRequestEntityTooLarge, "asset exceeds maximum size")
		return
	}
	size, err := saveAsset(cfg.DataPath, rp.Name(), tag, asset, r.Body, maxSize)
	if errors.Is(err, errAssetTooLarge) {
		apiError(w, http.StatusRequestEntityTooLarge, "asset exceeds maximum size")
		return
	}
	if err != nil {
		log.Error("api: failed to store asset", "repo", rp.Name(), "tag", tag, "asset", asset, "err", err)
		apiError(w, http.StatusInternalServerError, "failed to store asset")
		return
	}
	apiJSON(w, http.StatusCreated, map[string]any{
		"tag":  tag,
		"name": asset,
		"size": size,
	})
}

// apiDownloadAsset streams a stored release asset.
// GET /api/v1/repos/{repo}/releases/{tag}/assets/{name} — read access.
func apiDownloadAsset(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	tag := mux.Vars(r)["tag"]
	asset := mux.Vars(r)["name"]
	if !validAssetSegment(tag) || !validAssetSegment(asset) {
		apiError(w, http.StatusBadRequest, "invalid tag or asset name")
		return
	}

	cfg := config.FromContext(r.Context())
	f, err := os.Open(filepath.Join(assetDir(cfg.DataPath, rp.Name(), tag), asset))
	if err != nil {
		apiError(w, http.StatusNotFound, "asset not found")
		return
	}
	defer f.Close() //nolint:errcheck
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		apiError(w, http.StatusNotFound, "asset not found")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filenameSafe(asset)+`"`)
	http.ServeContent(w, r, asset, fi.ModTime(), f)
}
