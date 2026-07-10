#!/usr/bin/env bash
# run-act.sh — check out a just-pushed SHA and run its .github/workflows with
# nektos/act. The execution half of the zero-code CI recipe in ci.md § act.
#
# Called by a global post-receive hook (see ci.md) as:
#   run-act.sh <repo> <ref> <sha>
#
# Requirements on the box: git, curl, act, and Docker access for the user this
# runs as. Optional site config in $SOFT_SERVE_DATA_PATH/ci.env (shell syntax):
#   ACT_IMAGE=catthehacker/ubuntu:act-22.04   # runner image for ubuntu-latest
#   ACT_FLAGS=--pull=false                    # extra act flags (recommended)
#   SOFT_SERVE_API_URL=http://localhost:23232 # enable commit-status reporting
#   SOFT_SERVE_TOKEN=ss_...                   # token with write access
set -euo pipefail

REPO="${1:?repo name}"
REF="${2:?ref}"
SHA="${3:?sha}"

# If invoked straight from a hook (no systemd-run in between), git's hook
# environment would break the clone below. Harmless when already clean.
unset GIT_DIR GIT_WORK_TREE GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_QUARANTINE_PATH

DATA="${SOFT_SERVE_DATA_PATH:-/var/lib/soft-serve}"
# shellcheck source=/dev/null
[ -f "$DATA/ci.env" ] && . "$DATA/ci.env"
ACT_IMAGE="${ACT_IMAGE:-ghcr.io/catthehacker/ubuntu:act-latest}"

# Report a commit status back to Soft Serve, if configured. No-op otherwise.
report() { # state description
  [ -n "${SOFT_SERVE_API_URL:-}" ] && [ -n "${SOFT_SERVE_TOKEN:-}" ] || return 0
  curl -fsS -X POST "$SOFT_SERVE_API_URL/api/v1/repos/$REPO/statuses/$SHA" \
    -H "Authorization: token $SOFT_SERVE_TOKEN" \
    -H 'Content-Type: application/json' \
    -d "{\"state\":\"$1\",\"context\":\"act\",\"description\":\"$2\"}" \
    >/dev/null || echo "run-act: status report failed" >&2
}

BARE="$DATA/repos/$REPO.git"
[ -d "$BARE" ] || { echo "run-act: no such repo: $BARE" >&2; exit 1; }

WORK="$(mktemp -d "${TMPDIR:-/tmp}/run-act.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

git clone -q --no-checkout "$BARE" "$WORK/src"
git -C "$WORK/src" checkout -q --detach "$SHA"

# Most repos have no workflows — bail before touching Docker.
if ! ls "$WORK/src/.github/workflows/"*.y*ml >/dev/null 2>&1; then
  echo "run-act: $REPO@${SHA:0:8} has no workflows, skipping"
  exit 0
fi

# Synthetic push event so github.ref / github.sha are faithful inside the job.
cat > "$WORK/event.json" <<EOF
{"ref": "$REF", "after": "$SHA", "repository": {"full_name": "$REPO"}}
EOF

echo "run-act: $REPO@${SHA:0:8} ($REF) with $ACT_IMAGE"
report pending "act: workflows running"
# shellcheck disable=SC2086 # ACT_FLAGS is a flag string, word-split on purpose
if (cd "$WORK/src" && act push -e "$WORK/event.json" \
      -P "ubuntu-latest=$ACT_IMAGE" \
      --env GITHUB_REPOSITORY="$REPO" ${ACT_FLAGS:-}); then
  report success "act: workflows passed"
  echo "run-act: $REPO@${SHA:0:8} OK"
else
  rc=$?
  report failure "act: workflows failed"
  echo "run-act: $REPO@${SHA:0:8} FAILED (exit $rc)"
  exit "$rc"
fi
