package database

import (
	"context"

	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/db/models"
	"ssws.dev/soft/pkg/store"
)

type commitStatusStore struct{}

var _ store.CommitStatusStore = (*commitStatusStore)(nil)

// GetCommitStatuses implements store.CommitStatusStore.
func (*commitStatusStore) GetCommitStatuses(ctx context.Context, h db.Handler, repoID int64, sha string) ([]models.CommitStatus, error) {
	var statuses []models.CommitStatus
	query := h.Rebind(`SELECT * FROM commit_statuses
			WHERE repo_id = ? AND sha = ?
			ORDER BY context;`)
	err := h.SelectContext(ctx, &statuses, query, repoID, sha)
	return statuses, err
}

// ListCommitStatuses implements store.CommitStatusStore.
func (*commitStatusStore) ListCommitStatuses(ctx context.Context, h db.Handler, repoID int64, limit, offset int) ([]models.CommitStatus, error) {
	var statuses []models.CommitStatus
	query := h.Rebind(`SELECT * FROM commit_statuses
			WHERE repo_id = ?
			ORDER BY updated_at DESC, id DESC
			LIMIT ? OFFSET ?;`)
	err := h.SelectContext(ctx, &statuses, query, repoID, limit, offset)
	return statuses, err
}

// SetCommitStatus implements store.CommitStatusStore.
func (*commitStatusStore) SetCommitStatus(ctx context.Context, h db.Handler, repoID int64, sha, statusContext, state, description, targetURL string, creatorID int64) error {
	// ON CONFLICT ... DO UPDATE with `excluded` works on both sqlite and
	// postgres, matching the UNIQUE(repo_id, sha, context) constraint.
	query := h.Rebind(`INSERT INTO commit_statuses
			(repo_id, sha, context, state, description, target_url, creator_id, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT (repo_id, sha, context) DO UPDATE SET
				state = excluded.state,
				description = excluded.description,
				target_url = excluded.target_url,
				creator_id = excluded.creator_id,
				updated_at = CURRENT_TIMESTAMP;`)
	_, err := h.ExecContext(ctx, query, repoID, sha, statusContext, state, description, targetURL, creatorID)
	return err
}
