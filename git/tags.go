package git

import (
	"strings"
	"time"

	"github.com/aymanbagabas/git-module"
)

// Signature is a git signature (author, committer, or tagger).
type Signature = git.Signature

// ReleaseTag is a tag enriched for release listings: an annotated tag
// carries its own message and tagger, while a lightweight tag falls back to
// the target commit's author and committer date.
type ReleaseTag struct {
	Name      string
	Annotated bool
	Message   string // empty for lightweight tags
	Tagger    *Signature
	When      time.Time
	TargetSHA string
}

// ReleaseTags returns one page of the repository's tags, newest first (git's
// creatordate order, which handles annotated and lightweight tags uniformly),
// along with the total number of tags.
func (r *Repository) ReleaseTags(page, perPage int) ([]ReleaseTag, int, error) {
	names, err := r.Tags()
	if err != nil {
		return nil, 0, err
	}
	total := len(names)
	start := (page - 1) * perPage
	if start < 0 || start >= total {
		return []ReleaseTag{}, total, nil
	}
	end := min(start+perPage, total)

	out := make([]ReleaseTag, 0, end-start)
	for _, name := range names[start:end] {
		t, err := r.Tag(name)
		if err != nil {
			return nil, 0, err
		}
		rt := ReleaseTag{Name: name, TargetSHA: t.CommitID().String()}
		if t.Type() == git.ObjectTag {
			rt.Annotated = true
			rt.Message = strings.TrimRight(t.Message(), "\n")
			rt.Tagger = t.Tagger()
			if rt.Tagger != nil {
				rt.When = rt.Tagger.When
			}
		} else if c, err := t.Commit(); err == nil {
			rt.Tagger = c.Author
			rt.When = c.Committer.When
		}
		out = append(out, rt)
	}
	return out, total, nil
}
