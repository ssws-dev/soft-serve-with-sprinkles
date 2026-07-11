package git

import (
	"github.com/aymanbagabas/git-module"
)

// CompareMaxCommits bounds the commit list in a comparison (a var so tests
// can lower it; treat it as a constant otherwise).
var CompareMaxCommits = 250

// Comparison is the result of comparing two revisions, GitHub-style: the
// commits reachable from the head but not the base (from..to), and the diff
// of the head against the merge base (three-dot semantics — the base side's
// own changes don't pollute the diff).
type Comparison struct {
	// MergeBase is the common ancestor the diff is computed against. For
	// unrelated histories it falls back to the base revision itself.
	MergeBase string
	// TotalCommits is the full size of from..to; Commits is capped at
	// CompareMaxCommits.
	TotalCommits int64
	Commits      Commits
	Diff         *Diff
}

// Compare compares two revisions. from and to must already be resolved
// commit IDs (hex SHAs, not raw user input — they are passed to git before
// an --end-of-options guard).
func (r *Repository) Compare(from, to string) (*Comparison, error) {
	envs := git.CommandOptions{Envs: []string{"GIT_CONFIG_GLOBAL=/dev/null"}}

	base, err := r.Repository.MergeBase(from, to, git.MergeBaseOptions{
		CommandOptions: envs,
	})
	if err != nil {
		// Unrelated histories have no merge base; diff straight against from.
		base = from
	}

	spec := from + ".." + to
	total, err := r.Repository.RevListCount([]string{spec}, git.RevListCountOptions{
		CommandOptions: envs,
	})
	if err != nil {
		return nil, err
	}
	log, err := r.Repository.Log(spec, git.LogOptions{
		MaxCount:       CompareMaxCommits,
		CommandOptions: envs,
	})
	if err != nil {
		return nil, err
	}

	ddiff, err := r.Repository.Diff(to, DiffMaxFiles, DiffMaxFileLines, DiffMaxLineChars,
		git.DiffOptions{Base: base, CommandOptions: envs})
	if err != nil {
		return nil, err
	}

	commits := make(Commits, len(log))
	copy(commits, log)
	return &Comparison{
		MergeBase:    base,
		TotalCommits: total,
		Commits:      commits,
		Diff:         toDiff(ddiff),
	}, nil
}
