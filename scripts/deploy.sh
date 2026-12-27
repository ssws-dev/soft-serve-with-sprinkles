#!/usr/bin/env bash
#
# Deploy soft-serve-with-sprinkles to a Soft Serve VM that uses the Charm apt
# package + systemd layout (e.g. code-mesh, code-public).
#
# It builds the web UI and a static binary, ships it, backs up the data dir,
# and points the systemd unit at the fork via a drop-in — leaving the distro
# /usr/bin/soft untouched so rollback is a one-liner.
#
# Two transports:
#   * SSH (default) — ships over scp and runs the cutover via `ssh <host> sudo`.
#   * Incus (--incus) — for a guest with no login SSH (e.g. code-public, whose
#     OS login was closed off by the DMZ). Run this ON the Incus host (delphi);
#     <host> is then the guest NAME and the cutover runs via `incus exec` (root).
#
# Usage:
#   scripts/deploy.sh [--incus] [host]            # build + deploy   (default host: code-mesh)
#   scripts/deploy.sh rollback [--incus] [host]   # revert to the distro binary
#
# Env:
#   KEEP_BACKUPS=N  data-dir backups to retain on the target (default 3, 0 = keep all)
#
# Skins: if scripts/skins/<host>/ exists it is copied to the target's
# /var/lib/soft-serve/skin/ (logo.svg, favicon.png, ...). Point the instance's
# config.yaml `skin:` block at those files; see SPRINKLES.md "Skinning".
#
# SSH mode assumes:   ssh <host> works and the login user has passwordless sudo.
# Incus mode assumes: run on the Incus host; `incus exec <guest>` reaches it as root.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# This repo has its own go.mod; a go.work in a parent directory (e.g.
# ~/code/smithy/go.work) would otherwise make `go build` refuse to run.
export GOWORK=off
cd "$ROOT"

DROPIN=/etc/systemd/system/soft-serve.service.d/sprinkles.conf

# --- args: `rollback` (positional), `--incus` (flag), and the host/guest name ---
INCUS=0
ROLLBACK=0
HOST=""
for arg in "$@"; do
  case "$arg" in
    --incus)  INCUS=1 ;;
    rollback) ROLLBACK=1 ;;
    -*)       echo "unknown flag: $arg" >&2; exit 2 ;;
    *)        HOST="$arg" ;;
  esac
done
HOST="${HOST:-code-mesh}"
FLAG=""; [ "$INCUS" = 1 ] && FLAG="--incus "
# How many data-dir backups to keep on the target. They are written one per
# deploy and nothing else prunes them, so without a cap they grow forever.
# 0 keeps all. Validated here so a typo fails before anything is touched.
KEEP_BACKUPS="${KEEP_BACKUPS:-3}"
case "$KEEP_BACKUPS" in
  ""|*[!0-9]*) echo "KEEP_BACKUPS must be a non-negative integer, got: '$KEEP_BACKUPS'" >&2; exit 2 ;;
esac

# --- transport primitives -----------------------------------------------------
# ship copies the built binary into the target's /tmp; as_root runs a script as
# root on the target (incus exec is already root; ssh escalates with sudo).

ship() { # ship <local-file> [remote-path]  ->  <target>:<remote-path> (default /tmp/soft-sprinkles)
  local dest="${2:-/tmp/soft-sprinkles}"
  if [ "$INCUS" = 1 ]; then
    incus file push "$1" "$HOST$dest"
  else
    scp -o BatchMode=yes "$1" "$HOST:$dest"
  fi
}

as_root() { # as_root <script-text>  — run it as root on the target
  if [ "$INCUS" = 1 ]; then
    incus exec "$HOST" -- bash -c "$1"
  else
    ssh -o BatchMode=yes "$HOST" "sudo bash -s" <<<"$1"
  fi
}

if [ "$INCUS" = 1 ]; then
  command -v incus >/dev/null 2>&1 || {
    echo "incus not found — run --incus mode ON the Incus host (delphi)" >&2; exit 1; }
  incus info "$HOST" >/dev/null 2>&1 || {
    echo "incus guest '$HOST' not found (are you on the right host?)" >&2; exit 1; }
fi

if [ "$ROLLBACK" = 1 ]; then
  echo "==> Rolling back $HOST to the distro binary"
  as_root "rm -f $DROPIN && systemctl daemon-reload && systemctl restart soft-serve && systemctl is-active soft-serve"
  echo "==> Rolled back. (Data backups remain at the guest's /root/soft-serve-backup-*.tar.gz)"
  exit 0
fi

VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)-sprinkles"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
CDATE="$(git show -s --format=%cI HEAD 2>/dev/null || true)"

echo "==> Building web UI"
pnpm --dir web install --frozen-lockfile
pnpm --dir web build

echo "==> Building static binary $VERSION ($COMMIT) for linux/amd64"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X main.Version=$VERSION -X main.CommitSHA=$COMMIT -X main.CommitDate=$CDATE" \
  -o /tmp/soft-sprinkles ./cmd/soft

echo "==> Shipping to $HOST (via $([ "$INCUS" = 1 ] && echo incus || echo ssh))"
ship /tmp/soft-sprinkles
rm -f /tmp/soft-sprinkles

# Per-instance skin: shipped as a tarball next to the binary and unpacked by
# the cutover script into the data dir, where config.yaml's `skin:` paths
# resolve. Absent directory = nothing shipped and the instance keeps whatever
# skin/ it already has.
SKIN_DIR="$ROOT/scripts/skins/$HOST"
HAVE_SKIN=0
if [ -d "$SKIN_DIR" ]; then
  echo "==> Shipping skin from scripts/skins/$HOST"
  tar czf /tmp/soft-sprinkles-skin.tgz -C "$SKIN_DIR" .
  ship /tmp/soft-sprinkles-skin.tgz /tmp/soft-sprinkles-skin.tgz
  rm -f /tmp/soft-sprinkles-skin.tgz
  HAVE_SKIN=1
fi

echo "==> Installing + cutting over on $HOST (backs up the data dir first)"
# Quoted heredoc: no local expansion — $TS etc. run on the target.
read -r -d '' CUTOVER <<'SCRIPT' || true
set -euo pipefail
TS=$(date +%Y%m%d-%H%M%S)
install -m 0755 -o root -g root /tmp/soft-sprinkles /usr/local/bin/soft-sprinkles
rm -f /tmp/soft-sprinkles
mkdir -p /etc/systemd/system/soft-serve.service.d
cat > /etc/systemd/system/soft-serve.service.d/sprinkles.conf <<UNIT
[Service]
ExecStart=
ExecStart=/usr/local/bin/soft-sprinkles serve
UNIT
systemctl daemon-reload
systemctl stop soft-serve
# .ssh is the service account's own SSH directory (the forge's host and client
# keys are in ssh/, which is kept). It is left out so private keys there are
# neither read nor copied into /root; a restore from this tarball does not
# bring it back.
tar czf "/root/soft-serve-backup-$TS.tar.gz" --anchored --exclude=soft-serve/.ssh -C /var/lib soft-serve
echo "   backup: /root/soft-serve-backup-$TS.tar.gz"
if [ "${HAVE_SKIN:-0}" = 1 ] && [ -f /tmp/soft-sprinkles-skin.tgz ]; then
  # Owner follows the data dir so the service can read the files whoever
  # it runs as; existing files with the same name are replaced.
  mkdir -p /var/lib/soft-serve/skin
  tar xzf /tmp/soft-sprinkles-skin.tgz -C /var/lib/soft-serve/skin
  chown -R --reference=/var/lib/soft-serve /var/lib/soft-serve/skin
  rm -f /tmp/soft-sprinkles-skin.tgz
  echo "   skin:   $(ls -m /var/lib/soft-serve/skin)"
fi
systemctl start soft-serve

# Rotate: keep the newest KEEP, drop the rest. One tarball lands here per
# deploy and nothing else removes them; by 2026-09-06 code-mesh had 34 of them
# (4.8G) -- more than Docker and the CI run dirs combined on a 16G root.
# The names are timestamped and space-free, so `ls -t` ordering is safe.
#
# KEEP is re-validated here rather than trusted from the caller: an empty or
# non-numeric value would make `tail -n +$((KEEP + 1))` expand to `+1`, which
# selects EVERY backup -- including the one written seconds ago. Refuse instead.
KEEP="${KEEP_BACKUPS:-3}"
case "$KEEP" in
  ""|*[!0-9]*) echo "   rotate: KEEP_BACKUPS='$KEEP' is not a number -- keeping all" ;;
  0)           echo "   rotate: disabled (KEEP_BACKUPS=0) -- keeping all" ;;
  *)
    pruned=0
    for old in $(ls -1t /root/soft-serve-backup-*.tar.gz 2>/dev/null | tail -n +"$((KEEP + 1))"); do
      rm -f "$old"
      echo "   pruned: $old"
      pruned=$((pruned + 1))
    done
    echo "   rotate: kept newest $KEEP, pruned $pruned"
    # Deleting inside a guest does not hand the blocks back to a thin-provisioned
    # host volume (ZFS zvol, LVM thin, qcow2) until something discards them.
    # Best-effort: fstrim is unsupported on some filesystems, and that is fine.
    if [ "$pruned" -gt 0 ] && fstrim / 2>/dev/null; then echo "   trimmed: /"; fi
    ;;
esac
SCRIPT
as_root "KEEP_BACKUPS=$KEEP_BACKUPS
HAVE_SKIN=$HAVE_SKIN
$CUTOVER"

echo "==> Verifying"
read -r -d '' VERIFY <<'SCRIPT' || true
# --connect-timeout/--max-time bound every attempt so a slow-to-answer start
# (e.g. a box thrashing under a concurrent CI build) can't wedge the deploy —
# curl gives up per attempt and the retries stay bounded instead of hanging.
curl -sS --retry 20 --retry-delay 1 --retry-connrefused --connect-timeout 5 --max-time 10 -o /dev/null -w "   livez:   %{http_code}\n" http://localhost:23232/livez || echo "   livez:   (no healthy response within retry budget)"
printf "   version: "; /usr/local/bin/soft-sprinkles --version
printf "   active:  "; systemctl is-active soft-serve
SCRIPT
as_root "$VERIFY"

echo "==> Deployed to $HOST."
echo "    Rollback: scripts/deploy.sh rollback ${FLAG}$HOST"
