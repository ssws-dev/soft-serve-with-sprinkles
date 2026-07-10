package database

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/soft-serve/pkg/config"
	"github.com/charmbracelet/soft-serve/pkg/db"
	"github.com/charmbracelet/soft-serve/pkg/db/migrate"
)

const testSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// openMigratedDB opens a temp sqlite database with all migrations applied
// and a user + repo row for foreign keys.
func openMigratedDB(t *testing.T) (context.Context, *db.DB, int64, int64) {
	t.Helper()
	ctx := config.WithContext(context.TODO(), config.DefaultConfig())
	dbx, err := db.Open(ctx, "sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbx.Close() })
	if err := migrate.Migrate(ctx, dbx); err != nil {
		t.Fatal(err)
	}

	var userID, repoID int64
	if err := dbx.GetContext(ctx, &userID,
		`INSERT INTO users (username, admin, updated_at) VALUES ('tester', false, CURRENT_TIMESTAMP) RETURNING id;`); err != nil {
		t.Fatal(err)
	}
	if err := dbx.GetContext(ctx, &repoID,
		`INSERT INTO repos (name, project_name, description, private, mirror, hidden, user_id, updated_at)
		 VALUES ('t/repo', 'repo', '', false, false, false, ?, CURRENT_TIMESTAMP) RETURNING id;`, userID); err != nil {
		t.Fatal(err)
	}
	return ctx, dbx, repoID, userID
}

func TestCommitStatusUpsert(t *testing.T) {
	ctx, dbx, repoID, userID := openMigratedDB(t)
	s := &commitStatusStore{}

	// First report: pending.
	if err := s.SetCommitStatus(ctx, dbx, repoID, testSHA, "ci", "pending", "building", "http://ci/1", userID); err != nil {
		t.Fatal(err)
	}
	// Second context on the same commit.
	if err := s.SetCommitStatus(ctx, dbx, repoID, testSHA, "lint", "success", "", "", userID); err != nil {
		t.Fatal(err)
	}
	// Repost the first context: success replaces pending, no new row.
	if err := s.SetCommitStatus(ctx, dbx, repoID, testSHA, "ci", "success", "built", "http://ci/1", userID); err != nil {
		t.Fatal(err)
	}

	statuses, err := s.GetCommitStatuses(ctx, dbx, repoID, testSHA)
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 2 {
		t.Fatalf("got %d statuses, want 2 (upsert must not add rows)", len(statuses))
	}
	// Ordered by context: ci, lint.
	if statuses[0].Context != "ci" || statuses[0].State != "success" || statuses[0].Description != "built" {
		t.Errorf("ci status = %+v, want replaced success/built", statuses[0])
	}
	if statuses[1].Context != "lint" || statuses[1].State != "success" {
		t.Errorf("lint status = %+v", statuses[1])
	}
	if !statuses[0].CreatorID.Valid || statuses[0].CreatorID.Int64 != userID {
		t.Errorf("creator = %+v, want user %d", statuses[0].CreatorID, userID)
	}

	// Different commit: nothing.
	other, err := s.GetCommitStatuses(ctx, dbx, repoID, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("unexpected statuses for other sha: %+v", other)
	}
}
