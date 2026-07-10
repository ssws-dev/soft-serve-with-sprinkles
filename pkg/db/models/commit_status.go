package models

import (
	"database/sql"
	"time"
)

// CommitStatus is a CI status reported for a commit — one row per
// (repo, sha, context). Reposting a context replaces the previous state, so
// the table always holds the latest report per context.
type CommitStatus struct {
	ID          int64         `db:"id"`
	RepoID      int64         `db:"repo_id"`
	SHA         string        `db:"sha"`
	Context     string        `db:"context"`
	State       string        `db:"state"`
	Description string        `db:"description"`
	TargetURL   string        `db:"target_url"`
	CreatorID   sql.NullInt64 `db:"creator_id"`
	CreatedAt   time.Time     `db:"created_at"`
	UpdatedAt   time.Time     `db:"updated_at"`
}

// commitStatusSeverity orders states for the overall computation:
// failure > error > pending > success.
var commitStatusSeverity = map[string]int{
	"success": 0, "pending": 1, "error": 2, "failure": 3,
}

// OverallCommitState reduces a commit's per-context states to one state,
// taking the most severe. Empty input yields "".
func OverallCommitState(statuses []CommitStatus) string {
	overall := ""
	best := -1
	for _, s := range statuses {
		if sev := commitStatusSeverity[s.State]; sev > best {
			best = sev
			overall = s.State
		}
	}
	return overall
}
