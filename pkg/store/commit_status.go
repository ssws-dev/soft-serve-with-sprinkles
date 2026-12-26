package store

import (
	"context"

	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/db/models"
)

// CommitStatusStore manages CI statuses reported for commits.
type CommitStatusStore interface {
	// GetCommitStatuses returns a commit's statuses, one per context,
	// ordered by context name.
	GetCommitStatuses(ctx context.Context, h db.Handler, repoID int64, sha string) ([]models.CommitStatus, error)
	// ListCommitStatuses returns a repository's statuses across all of
	// its commits, most recently reported first.
	ListCommitStatuses(ctx context.Context, h db.Handler, repoID int64, limit, offset int) ([]models.CommitStatus, error)
	// SetCommitStatus upserts the status for (repo, sha, context) — the
	// latest report per context wins.
	SetCommitStatus(ctx context.Context, h db.Handler, repoID int64, sha, statusContext, state, description, targetURL string, creatorID int64) error
}
