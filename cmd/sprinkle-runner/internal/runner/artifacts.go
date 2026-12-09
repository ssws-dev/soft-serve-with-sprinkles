package runner

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// artifactsDirName is the directory inside a run dir that act's artifact
// server writes to. It lives in the run dir so pruning a run prunes its
// artifacts with it.
const artifactsDirName = "artifacts"

// Artifact is one downloadable file a run's workflows uploaded.
type Artifact struct {
	// Name is the file's base name, e.g. "test-results.zip". It is the
	// download key, so it is unique within a run.
	Name string
	Size int64

	path string
}

// listArtifactFiles walks an artifact directory and returns its files, keyed
// by base name and sorted by it.
//
// act lays a v4 upload out as <dir>/<act run id>/<name>/<name>.zip. Rather
// than depend on that shape, every regular file below dir is an artifact and
// its base name identifies it; names that would not survive as a single safe
// URL segment are skipped, and when two files share a base name the first in
// walk order wins.
func listArtifactFiles(dir string) []Artifact {
	var out []Artifact
	seen := map[string]bool{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error { //nolint:errcheck
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		name := d.Name()
		if !runSegmentRe.MatchString(name) || seen[name] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		seen[name] = true
		out = append(out, Artifact{Name: name, Size: info.Size(), path: p})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// artifactDir resolves a run ID to its artifact directory, with the same
// segment validation as LogPath.
func (r *Runner) artifactDir(runID string) (string, bool) {
	parts := strings.Split(runID, "/")
	if len(parts) != 2 || !runSegmentRe.MatchString(parts[0]) || !runSegmentRe.MatchString(parts[1]) {
		return "", false
	}
	return filepath.Join(r.cfg.Workdir, "runs", parts[0], parts[1], artifactsDirName), true
}

// ListArtifacts returns the artifacts stored for a run, or nil when it has
// none (including while its uploads are still in flight and when artifacts
// are disabled).
func (r *Runner) ListArtifacts(runID string) []Artifact {
	dir, ok := r.artifactDir(runID)
	if !ok {
		return nil
	}
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	return listArtifactFiles(dir)
}

// ArtifactPath resolves one artifact of a run to its file. The name is only
// ever compared against names found on disk, never joined into a path, so it
// cannot escape the run dir.
func (r *Runner) ArtifactPath(runID, name string) (string, bool) {
	for _, a := range r.ListArtifacts(runID) {
		if a.Name == name {
			return a.path, true
		}
	}
	return "", false
}
