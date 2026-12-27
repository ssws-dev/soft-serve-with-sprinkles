#!/usr/bin/env bash
# Install the jj companion (sprinkle-jj) and upstream's jj-server into an
# Incus guest that already runs the forge. Experimental: see docs/jj.md.
#
#   scripts/jj/install.sh <guest> <public-url> [forge-http-address]
#   scripts/jj/install.sh uninstall <guest>        # stop and disable; data is kept
#
# e.g. scripts/jj/install.sh code-mesh https://code.bcc.sh http://127.0.0.1:23232
#
# It needs two binaries built from https://github.com/jj-vcs/jj-server, the
# server and its jj client: set JJ_SERVER_BINS to the directory that holds
# them as `jj-server` and `jj`.
#
# Before the first run, put a forge token the service may fetch with into the
# guest at /etc/sprinkle-jj/forge.token (root:sprinkle-jj 0640). It needs no
# right to push: pushes are made with each user's own token. The script
# stops, changing nothing else, if the token is missing.
#
# A guest set up by the earlier spike (user, unit and directories named
# "jjforge") is moved to the new names on the first run, after a backup of
# its data to /root.
set -euo pipefail
here=$(cd "$(dirname "$0")/../.." && pwd)

if [ "${1:-}" = uninstall ]; then
  guest=${2:?guest}
  incus exec "$guest" -- bash -c 'systemctl disable --now sprinkle-jj jj-server 2>/dev/null; systemctl is-active sprinkle-jj jj-server || true'
  echo "stopped; /var/lib/sprinkle-jj and /etc/sprinkle-jj are left in place"
  exit 0
fi

guest=${1:?guest}; public=${2:?public url}; forge=${3:-http://127.0.0.1:23232}
bins=${JJ_SERVER_BINS:?set JJ_SERVER_BINS to the directory holding the jj-server and jj binaries}
for f in "$bins/jj-server" "$bins/jj"; do [ -x "$f" ] || { echo "missing $f" >&2; exit 1; }; done
build=$(mktemp)
trap 'rm -f "$build"' EXIT
(cd "$here" && GOWORK=off CGO_ENABLED=0 go build -o "$build" ./cmd/sprinkle-jj)

incus exec "$guest" -- bash -c '
  set -e
  command -v git >/dev/null || { echo "git is not installed in the guest" >&2; exit 1; }
  if id jjforge >/dev/null 2>&1 && ! id sprinkle-jj >/dev/null 2>&1; then
    echo "moving the spike install (jjforge) to its new name"
    systemctl disable --now jjforge jj-server 2>/dev/null || true
    backup=/root/jjforge-before-rename-$(date +%Y%m%d-%H%M%S).tar.gz
    (umask 077; tar czf "$backup" -C / var/lib/jjforge etc/jjforge)
    echo "   backup: $backup"
    usermod -l sprinkle-jj jjforge
    groupmod -n sprinkle-jj jjforge
    mv /var/lib/jjforge /var/lib/sprinkle-jj
    usermod -d /var/lib/sprinkle-jj sprinkle-jj
    mv /etc/jjforge /etc/sprinkle-jj
    rm -f /etc/sprinkle-jj/jjforge.env /etc/systemd/system/jjforge.service /usr/local/bin/jjforge
  fi
  id sprinkle-jj >/dev/null 2>&1 || useradd --system --home-dir /var/lib/sprinkle-jj --shell /usr/sbin/nologin sprinkle-jj
  install -d -o sprinkle-jj -g sprinkle-jj -m 0750 /var/lib/sprinkle-jj /var/lib/sprinkle-jj/server /var/lib/sprinkle-jj/state
  install -d -o root -g sprinkle-jj -m 0750 /etc/sprinkle-jj
  if [ ! -s /etc/sprinkle-jj/upstream.token ]; then
    (umask 027; head -c 32 /dev/urandom | base64 | tr -d "=+/" > /etc/sprinkle-jj/upstream.token)
    chown root:sprinkle-jj /etc/sprinkle-jj/upstream.token
  fi
  test -s /etc/sprinkle-jj/forge.token || { echo "put a forge token in /etc/sprinkle-jj/forge.token first" >&2; exit 3; }
'
push() { incus file push -q "$1" "$guest$2.new" && incus exec "$guest" -- bash -c "chmod 0755 $2.new && chown root:root $2.new && mv $2.new $2"; }
push "$bins/jj-server" /usr/local/bin/jj-server
push "$bins/jj" /usr/local/bin/jj-server-client
push "$build" /usr/local/bin/sprinkle-jj
incus file push -q "$here/scripts/jj/jj-server.service" "$guest/etc/systemd/system/jj-server.service"
incus file push -q "$here/scripts/jj/sprinkle-jj.service" "$guest/etc/systemd/system/sprinkle-jj.service"
incus exec "$guest" -- bash -c "
  set -e
  # The file is rewritten, except for a SPRINKLE_JJ_CI_FLAGS line somebody
  # added by hand (CI for changes in progress, docs/jj.md).
  ci=\$(grep '^SPRINKLE_JJ_CI_FLAGS=' /etc/sprinkle-jj/sprinkle-jj.env 2>/dev/null || true)
  printf 'SPRINKLE_JJ_LISTEN=0.0.0.0:28081\nSPRINKLE_JJ_FORGE=%s\nSPRINKLE_JJ_PUBLIC_URL=%s\n' '$forge' '$public' > /etc/sprinkle-jj/sprinkle-jj.env
  [ -z \"\$ci\" ] || printf '%s\n' \"\$ci\" >> /etc/sprinkle-jj/sprinkle-jj.env
  systemctl daemon-reload
  systemctl enable -q jj-server sprinkle-jj
  systemctl restart jj-server && sleep 1 && systemctl restart sprinkle-jj && sleep 1
  systemctl is-active jj-server sprinkle-jj
  # No curl in a minimal guest: ask over bash's own TCP.
  exec 3<>/dev/tcp/127.0.0.1/28081 && printf 'GET /jj/v1/health HTTP/1.0\r\n\r\n' >&3 && tail -n1 <&3
"
