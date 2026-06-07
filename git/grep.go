package git

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/aymanbagabas/git-module"
)

// GrepMatch is a single content-search hit.
type GrepMatch struct {
	Path string
	Line int
	Text string
}

var grepLineRe = regexp.MustCompile(`^(.*?):(\d+):(.*)$`)

// GrepContent searches the repository's tree at ref for a literal,
// case-insensitive pattern (skipping binary files) and returns up to max
// matches. It uses `git grep`, which exits non-zero with no output when there
// are no matches — that is reported as an empty result, not an error.
func (r *Repository) GrepContent(ref *Reference, pattern string, max int) ([]GrepMatch, error) {
	out, err := git.NewCommand("grep", "-n", "-I", "-i", "-F", "--no-color", "-e", pattern, ref.ID).
		RunInDirWithTimeout(0, r.Path)
	if err != nil && len(out) == 0 {
		return nil, nil
	}

	prefix := ref.ID + ":"
	var matches []GrepMatch
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		line = strings.TrimPrefix(line, prefix)
		m := grepLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		matches = append(matches, GrepMatch{Path: m[1], Line: n, Text: m[3]})
		if max > 0 && len(matches) >= max {
			break
		}
	}
	return matches, nil
}
