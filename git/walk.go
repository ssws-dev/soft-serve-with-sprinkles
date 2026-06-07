package git

import (
	"strings"

	"github.com/aymanbagabas/git-module"
)

// AllFiles returns the paths of every file (blob) in the repository at ref,
// recursively, using a single `git ls-tree -r` call. Directories are omitted.
func (r *Repository) AllFiles(ref *Reference) ([]string, error) {
	out, err := git.NewCommand("ls-tree", "-r", "--name-only", "-z").
		AddArgs(ref.ID).
		RunInDirWithTimeout(0, r.Path)
	if err != nil {
		return nil, err
	}
	raw := strings.Split(strings.Trim(string(out), "\x00"), "\x00")
	files := make([]string, 0, len(raw))
	for _, p := range raw {
		if p != "" {
			files = append(files, p)
		}
	}
	return files, nil
}
