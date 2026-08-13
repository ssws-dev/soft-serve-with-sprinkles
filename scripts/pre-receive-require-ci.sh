#!/usr/bin/env bash
# pre-receive-require-ci.sh — branch protection: reject pushes to protected
# branches unless CI reported success for the pushed tip. The gate half of a
# PR workflow, with zero server code — see ci.md § Branch protection.
#
# Install PER REPO (only per-repo pre-receive hooks can block a push;
# global hooks' exit codes are ignored):
#   $SOFT_SERVE_DATA_PATH/repos/<repo>.git/hooks/pre-receive.d/require-ci
#   (chmod +x; owned by the user Soft Serve runs as)
#
# Config (environment, or the same $SOFT_SERVE_DATA_PATH/ci.env the act
# recipe uses):
#   SOFT_SERVE_API_URL   base URL for the statuses API (e.g. http://localhost:23232)
#   SOFT_SERVE_TOKEN     read-access token — needed for private repos
#   PROTECTED_REFS       space-separated refs to gate (default: refs/heads/main)
#   REQUIRED_CONTEXT     require this specific status context instead of the
#                        overall verdict (optional, e.g. "sprinkle-runner")
#   BYPASS_USERS         space-separated usernames allowed to skip the gate
set -euo pipefail

DATA="${SOFT_SERVE_DATA_PATH:-/var/lib/soft-serve}"
# shellcheck source=/dev/null
[ -f "$DATA/ci.env" ] && . "$DATA/ci.env"

PROTECTED_REFS="${PROTECTED_REFS:-refs/heads/main}"
API="${SOFT_SERVE_API_URL:-http://localhost:23232}"

# Pushers on the bypass list skip the gate entirely.
for u in ${BYPASS_USERS:-}; do
  if [ "$u" = "${SOFT_SERVE_USERNAME:-}" ]; then
    exit 0
  fi
done

# overall <sha> — echo the aggregate CI state for a commit ("" when none).
overall() {
  local url="$API/api/v1/repos/$SOFT_SERVE_REPO_NAME/statuses?sha=$1"
  local body
  if ! body=$(curl -fsS --max-time 10 \
      ${SOFT_SERVE_TOKEN:+-H "Authorization: token $SOFT_SERVE_TOKEN"} \
      "$url" 2>/dev/null); then
    echo ""
    return
  fi
  # No match means "no status yet", which is a normal answer here, not an
  # error — but grep exits 1 on no match and `head` can leave grep with a
  # SIGPIPE, either of which trips pipefail. Without the `|| true` the caller's
  # `state=$(overall …)` assignment fails and `set -e` kills the hook before it
  # can explain itself: the push is refused with no reason shown, which is the
  # most common case of all (a fresh commit CI has not seen).
  if [ -n "${REQUIRED_CONTEXT:-}" ]; then
    # state of one specific context: "context":"NAME" ... "state":"..."
    { echo "$body" | grep -o "\"context\":\"$REQUIRED_CONTEXT\",\"state\":\"[a-z]*\"" \
      | head -1 | grep -o '"state":"[a-z]*"' | cut -d'"' -f4; } || true
  else
    { echo "$body" | grep -o '"overall":"[a-z]*"' | cut -d'"' -f4; } || true
  fi
}

protected() {
  for p in $PROTECTED_REFS; do
    [ "$p" = "$1" ] && return 0
  done
  return 1
}

while read -r _old new ref; do
  # deletions and non-protected refs pass through
  [ "$new" = "0000000000000000000000000000000000000000" ] && continue
  protected "$ref" || continue

  state=$(overall "$new")

  # A --no-ff merge commit is a tip CI never saw; accept if the merged-in
  # side (second parent) is green. Objects are readable here even though
  # the ref hasn't moved yet.
  if [ "$state" != "success" ]; then
    if parent2=$(git rev-parse --verify --quiet "$new^2"); then
      state=$(overall "$parent2")
      checked="$new (merge commit — checked its merged-in parent ${parent2:0:8})"
    else
      checked="$new"
    fi
  else
    checked="$new"
  fi

  if [ "$state" != "success" ]; then
    echo "----------------------------------------------------------------" >&2
    echo "push to $ref rejected: CI is not green for ${checked:0:72}" >&2
    if [ -z "$state" ]; then
      echo "no CI status found — push your branch first so CI runs on it," >&2
      echo "then merge fast-forward (or --no-ff) and push again." >&2
    else
      echo "CI state: $state" >&2
    fi
    echo "----------------------------------------------------------------" >&2
    exit 1
  fi
done

exit 0
