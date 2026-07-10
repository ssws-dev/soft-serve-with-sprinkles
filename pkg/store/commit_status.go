package store

import (
	"context"

	"github.com/charmbracelet/soft-serve/pkg/db"
	"github.com/charmbracelet/soft-serve/pkg/db/models"
)

// CommitStatusStore manages CI statuses reported for commits.
type CommitStatusStore interface {
	// GetCommitStatuses returns a commit's statuses, one per context,
	// ordered by context name.
	GetCommitStatuses(ctx context.Context, h db.Handler, repoID int64, sha string) ([]models.CommitStatus, error)
	// SetCommitStatus upserts the status for (repo, sha, context) — the
	// latest report per context wins.
	SetCommitStatus(ctx context.Context, h db.Handler, repoID int64, sha, statusContext, state, description, targetURL string, creatorID int64) error
}
