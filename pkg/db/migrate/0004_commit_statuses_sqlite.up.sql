-- Commit statuses (forge-parity.md § CI/CD v1): external CI reports build
-- state per (repo, sha, context). Latest-per-context wins — the API layer
-- upserts on the UNIQUE constraint, so no status history is kept.
CREATE TABLE IF NOT EXISTS commit_statuses (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  repo_id INTEGER NOT NULL,
  sha TEXT NOT NULL,
  context TEXT NOT NULL,
  state TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  target_url TEXT NOT NULL DEFAULT '',
  creator_id INTEGER,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at DATETIME NOT NULL,
  UNIQUE (repo_id, sha, context),
  CONSTRAINT repo_id_fk
  FOREIGN KEY(repo_id) REFERENCES repos(id)
  ON DELETE CASCADE
  ON UPDATE CASCADE,
  CONSTRAINT creator_id_fk
  FOREIGN KEY(creator_id) REFERENCES users(id)
  ON DELETE SET NULL
  ON UPDATE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_commit_statuses_repo_sha
  ON commit_statuses (repo_id, sha);
