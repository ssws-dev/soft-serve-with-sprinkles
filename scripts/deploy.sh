#!/usr/bin/env bash
#
# Deploy soft-serve-with-sprinkles to a Soft Serve VM that uses the Charm apt
# package + systemd layout (e.g. code-mesh, and later code-public).
#
# It builds the web UI and a static binary, ships it, backs up the data dir,
# and points the systemd unit at the fork via a drop-in — leaving the distro
# /usr/bin/soft untouched so rollback is a one-liner.
#
# Usage:
#   scripts/deploy.sh [host]            # build + deploy   (default host: code-mesh)
#   scripts/deploy.sh rollback [host]   # revert to the distro binary
#
# Assumes: ssh <host> works and the login user has passwordless sudo.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

DROPIN=/etc/systemd/system/soft-serve.service.d/sprinkles.conf

if [ "${1:-}" = "rollback" ]; then
  HOST="${2:-code-mesh}"
  echo "==> Rolling back $HOST to the distro binary"
  ssh -o BatchMode=yes "$HOST" \
    "sudo rm -f $DROPIN && sudo systemctl daemon-reload && sudo systemctl restart soft-serve && systemctl is-active soft-serve"
  echo "==> Rolled back. (Data backups remain at root's ~/soft-serve-backup-*.tar.gz)"
  exit 0
fi

HOST="${1:-code-mesh}"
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

echo "==> Shipping to $HOST"
scp -o BatchMode=yes /tmp/soft-sprinkles "$HOST:/tmp/soft-sprinkles"
rm -f /tmp/soft-sprinkles

echo "==> Installing + cutting over on $HOST (backs up the data dir first)"
ssh -o BatchMode=yes "$HOST" "sudo bash -s" <<'REMOTE'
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
tar czf "/root/soft-serve-backup-$TS.tar.gz" -C /var/lib soft-serve
echo "   backup: /root/soft-serve-backup-$TS.tar.gz"
systemctl start soft-serve
REMOTE

echo "==> Verifying"
ssh -o BatchMode=yes "$HOST" '
  curl -sS --retry 20 --retry-delay 1 --retry-connrefused -o /dev/null -w "   livez:   %{http_code}\n" http://localhost:23232/livez
  printf "   version: "; /usr/local/bin/soft-sprinkles --version
  printf "   active:  "; systemctl is-active soft-serve
'
echo "==> Deployed to $HOST."
echo "    Rollback: scripts/deploy.sh rollback $HOST"
