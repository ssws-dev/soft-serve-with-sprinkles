#!/usr/bin/env bash
# natorinator.com → code-public tenant: the steps the agent could not run
# itself (production deploy, tunnel ingress, Pages domain, DNS). Each step
# verifies before the next; stop anywhere and the previous state still serves.
# Config block and skin logo are already on the guest. See tenant-site.md.
set -euo pipefail
cd "$(dirname "$0")/.."
TOK=$(ho secret get cloudflare/provisioning-token)
ACCT=9167b9cf544ff81832e2114ed944e938
TUN=e45e0b4a-875e-4d8f-b22b-bc513dceb7bf           # tunnel "code-public"
ZID=be9a935cd1ae3ebdc8023b7b6807b3a8               # zone natorinator.com
APEX_REC=4dcf205aa95fc4e817f433ae8827cb86          # CNAME natorinator.com -> natorinator-com.pages.dev
WWW_REC=825b6878a31661e041b7c75f83d26b4f           # CNAME www -> webredir.vip.gandi.net
CF="https://api.cloudflare.com/client/v4"
cf() { curl -sS -H "Authorization: Bearer $TOK" -H "Content-Type: application/json" "$@"; }
ok() { python3 -c 'import sys,json; d=json.load(sys.stdin); print("  success:", d["success"], "" if d["success"] else d.get("errors")); sys.exit(0 if d["success"] else 1)'; }

echo "== 1. deploy the tenant-capable build"
scripts/deploy.sh --incus code-public
incus exec code-public -- bash -c 'sleep 2; if journalctl -u soft-serve -n 8 --no-pager | grep -E "FATA"; then exit 1; fi; echo "  started clean"'

echo "== 2. verify inside the guest by Host header"
incus exec code-public -- bash -c '
  H="Host: natorinator.com"
  curl -sf -H "$H" localhost:23232/api/v1/meta | grep -q "\"prefix\":\"natorinator/\"" && echo "  meta: tenant ok"
  curl -sf -H "$H" localhost:23232/api/v1/landing | grep -q "finest -inators" && echo "  landing: ok"
  [ "$(curl -s -o /dev/null -w "%{http_code}" -H "$H" localhost:23232/skin/logo)" = 200 ] && echo "  logo: ok"
  [ "$(curl -s -o /dev/null -w "%{http_code}" -H "$H" localhost:23232/api/v1/repos/smithy/tokenator)" = 404 ] && echo "  other prefix: 404 ok"
  if curl -sf localhost:23232/api/v1/meta | grep -q tenant; then echo "  BARE HOST LEAKS TENANT"; exit 1; fi
  echo "  bare host: unchanged"
'

echo "== 3. tunnel ingress: add natorinator.com + www (keeps code.middlefork.org)"
cf -X PUT --data '{"config":{"ingress":[
  {"hostname":"code.middlefork.org","service":"http://localhost:23232"},
  {"hostname":"natorinator.com","service":"http://localhost:23232"},
  {"hostname":"www.natorinator.com","service":"http://localhost:23232"},
  {"service":"http_status:404"}]}}' "$CF/accounts/$ACCT/cfd_tunnel/$TUN/configurations" | ok

echo "== 4. detach natorinator.com from the Pages project (natorinator-com.pages.dev stays as rollback)"
cf -X DELETE "$CF/accounts/$ACCT/pages/projects/natorinator-com/domains/natorinator.com" | ok

echo "== 5. DNS: apex + www -> tunnel (proxied)"
cf -X PATCH --data "{\"type\":\"CNAME\",\"name\":\"natorinator.com\",\"content\":\"$TUN.cfargotunnel.com\",\"proxied\":true}" "$CF/zones/$ZID/dns_records/$APEX_REC" | ok
cf -X PATCH --data "{\"type\":\"CNAME\",\"name\":\"www\",\"content\":\"$TUN.cfargotunnel.com\",\"proxied\":true}" "$CF/zones/$ZID/dns_records/$WWW_REC" | ok

echo "== 6. verify from outside (the edge may take a few seconds)"
for _ in 1 2 3 4 5 6; do
  if curl -sf https://natorinator.com/api/v1/meta | grep -q '"prefix":"natorinator/"'; then break; fi; sleep 5
done
curl -sI https://natorinator.com | head -1
curl -s https://natorinator.com/api/v1/meta | python3 -c 'import sys,json; d=json.load(sys.stdin); print("  skin:", d["skin"].get("title"), "| tenant:", d.get("tenant"))'
curl -s https://natorinator.com/api/v1/landing | python3 -c 'import sys,json; print("  landing:", json.load(sys.stdin)["path"])'
echo "  __SKIN__ in page: $(curl -s https://natorinator.com/ | grep -c 'window.__SKIN__=')"
curl -sI https://www.natorinator.com | head -1
echo "DONE: open https://natorinator.com in light and dark mode."
