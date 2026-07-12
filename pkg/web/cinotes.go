package web

// CI results that travel with clones: final commit statuses are mirrored
// into git-appraise's CI notes ref (refs/notes/devtools/ci), the format its
// tooling — and our reviews rendering — already understands. Best-effort by
// design: a failed mirror never fails the status write. Gated by the
// statuses.mirror_ci_notes config key.

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/aymanbagabas/git-module"
	"github.com/google/git-appraise/review/ci"
)

// mirrorCINote appends a git-appraise CI report for sha to the repository at
// repoPath. state is one of success/failure/error; git-appraise only models
// success and failure, so error maps to failure.
//
// The append is run directly (not via git-appraise's AppendNote) so the
// committer identity can be pinned — the server's OS user typically has no
// gitconfig, and `git notes append` refuses to run without an identity.
func mirrorCINote(repoPath, sha, statusContext, state, targetURL string) error {
	status := ci.StatusSuccess
	if state != "success" {
		status = ci.StatusFailure
	}
	note, err := json.Marshal(ci.Report{
		Timestamp: strconv.FormatInt(time.Now().Unix(), 10),
		URL:       targetURL,
		Status:    status,
		Agent:     statusContext,
	})
	if err != nil {
		return err
	}
	_, err = git.NewCommand("notes", "--ref", ci.Ref, "append", "-m", string(note), "--end-of-options", sha).
		AddEnvs(
			"GIT_AUTHOR_NAME=Soft Serve", "GIT_AUTHOR_EMAIL=soft-serve@localhost",
			"GIT_COMMITTER_NAME=Soft Serve", "GIT_COMMITTER_EMAIL=soft-serve@localhost",
		).
		RunInDirWithTimeout(0, repoPath)
	return err
}
