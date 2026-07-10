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
