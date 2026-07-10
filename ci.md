# CI/CD with Soft Serve

Soft Serve has **no built-in CI runner** — there is no Actions tab, no pipeline
engine, no YAML-in-repo. That's by design: it's a Git server you drive over SSH,
not a forge. So "CI/CD with Soft Serve" always means **trigger something external
when a push lands**.

This Soft Serve ships two native trigger mechanisms, plus a mirror escape hatch:

| Mechanism | Runs | Reaches | Use it for |
| --- | --- | --- | --- |
| **Server-side git hooks** | On the server, as the `soft-serve` user, synchronously | Anything the box can reach (no network restrictions) | Same-box "push → deploy", or `curl` an internal CI API |
| **Webhooks** | Out from the server, async HTTP POST | **Public** endpoints only (SSRF-blocked from private IPs — see below) | External CI that accepts a generic webhook (Jenkins, Buildbot, a custom receiver). ⚠️ Woodpecker/Drone do *not* — they require forge integration for OAuth. |
| **Mirror out** | A hook that `git push`es elsewhere | A forge with its own CI (GitHub/GitLab) | Borrowing the GitHub Actions / GitLab CI ecosystem |

> **No status comes back.** Soft Serve does not display build status, checks, or
> pipeline results. Whatever you trigger reports success/failure in *its own* UI,
> not here. The web UI in this fork is read-only.

---

## Option A — Server-side git hooks

The classic, dependency-free path: a script that runs on the server on every push.
Soft Serve supports the four standard Git server hooks — `pre-receive`, `update`,
`post-receive`, `post-update` — at two levels:

- **Global hooks** — run for **every repository**. This is the upstream-recommended
  way to wire up CI/CD.
- **Per-repo hooks** — run only for one repository.

All hooks run on the server, as the OS user Soft Serve runs as, with full network
and filesystem access (no SSRF restriction — unlike webhooks). Your scripts get
`SOFT_SERVE_REPO_NAME` (which repo was pushed) and `SOFT_SERVE_DATA_PATH` in the
environment.

| Hook | Fires | Receives |
| --- | --- | --- |
| `pre-receive` | Once, before any ref updates | stdin: `<old-sha> <new-sha> <ref>` lines |
| `update` | Once per ref | args: `<ref> <old-sha> <new-sha>` |
| `post-receive` | Once, after all refs updated | stdin: `<old-sha> <new-sha> <ref>` lines |
| `post-update` | Once, after refs updated | args: updated ref names |

> Soft Serve fires the **push** and **branch/tag** *webhooks* internally from the
> `update` stage, so those go out before your `post-receive` runs.

### Global hooks (recommended for CI/CD)

A single executable file per hook, directly in the data dir:

```
$SOFT_SERVE_DATA_PATH/hooks/
  pre-receive
  update
  post-receive
  post-update
```

Create one, `chmod +x` it, and it runs for every push to every repo — branch on
`$SOFT_SERVE_REPO_NAME` to scope it. **Important:** a global hook's exit code is
**ignored** — it's fire-and-forget, so it can notify/deploy but **cannot block a
push.** (To reject a push, use a per-repo `pre-receive` — see below.)

`$SOFT_SERVE_DATA_PATH/hooks/post-receive` — notify an internal CI runner:

```bash
#!/usr/bin/env bash
set -euo pipefail
# post-receive: refs arrive on stdin as "<old> <new> <ref>"
while read -r old new ref; do
  # hooks run on the box, so private/mesh addresses are reachable
  curl -fsS -X POST "http://ci.internal:8000/build" \
    -H 'Content-Type: application/json' \
    -d "{\"repo\":\"${SOFT_SERVE_REPO_NAME}\",\"ref\":\"${ref}\",\"sha\":\"${new}\"}" \
    || echo "soft-serve: CI notify failed" >&2
done
```

### Per-repo hooks

Each repo also has auto-generated hook dispatchers with a `<hook>.d/` directory
beside each:

```
$SOFT_SERVE_DATA_PATH/repos/<repo>.git/hooks/
  pre-receive       pre-receive.d/
  update            update.d/
  post-receive      post-receive.d/
  post-update       post-update.d/
```

The top-level hook files are **auto-generated and marked `DO NOT MODIFY`** — they
dispatch to *every executable file* in the matching `.d/` directory (one of which
is Soft Serve's own internal hook). **Add your scripts to the `.d/` directory**,
never the generated files. Unlike global hooks, a `.d/` script's **exit code does
propagate** — the dispatcher exits on the first non-zero code — so a per-repo
`pre-receive.d/` script *can* reject a push.

`post-receive.d/deploy` — push-to-deploy one repo on the same box:

```bash
#!/usr/bin/env bash
set -euo pipefail

DEPLOY_BRANCH="refs/heads/main"
WORKTREE="/srv/www/${SOFT_SERVE_REPO_NAME}"
GIT_DIR="${GIT_DIR:-$PWD}"   # git sets GIT_DIR to the bare repo for hooks

while read -r oldrev newrev ref; do
  [ "$ref" = "$DEPLOY_BRANCH" ] || continue

  echo "soft-serve: deploying ${SOFT_SERVE_REPO_NAME}@${newrev:0:8}"
  mkdir -p "$WORKTREE"
  git --work-tree="$WORKTREE" --git-dir="$GIT_DIR" checkout -f "${newrev}"

  # ...build/restart/notify here...
  # systemctl --user restart "myapp@${SOFT_SERVE_REPO_NAME}" || true
done
```

**Caveats**

- Hooks live in the **data directory**, not in source control — back them up (the
  data-dir backup in `scripts/deploy.sh` covers this). Per-repo `.d/` scripts are
  recreated empty when a repo is created, so re-add them after recreating a repo;
  global hooks are unaffected.
- `pre-receive`/`update` run *before* the push is accepted — slow work there
  blocks the pusher. Do heavy lifting in `post-receive` or hand off to a queue.

---

## Option B — Webhooks

A managed, DB-backed webhook system: Soft Serve sends a signed HTTP POST to a URL
you register, on the events you select, with a delivery log you can inspect and
replay.

### Managing webhooks (admin only)

All webhook commands require **admin** access and run over SSH:

```bash
# Connect to the SSH endpoint (here code-mesh.m.bcc.sh:23231; use your own host).
# Create — events are comma-separated; secret signs the payload
ssh -p 23231 code-mesh.m.bcc.sh repo webhook create OWNER/REPO https://ci.example.com/hook \
  --events push,branch_tag_create \
  --secret "$(openssl rand -hex 32)" \
  --content-type json \
  --active

ssh -p 23231 code-mesh.m.bcc.sh repo webhook list   OWNER/REPO
ssh -p 23231 code-mesh.m.bcc.sh repo webhook update OWNER/REPO <ID> --events push --active true
ssh -p 23231 code-mesh.m.bcc.sh repo webhook delete OWNER/REPO <ID>

# Deliveries — debug what was sent and what came back
ssh -p 23231 code-mesh.m.bcc.sh repo webhook deliveries list      OWNER/REPO <ID>            # ✅/❌ + event + time
ssh -p 23231 code-mesh.m.bcc.sh repo webhook deliveries get       OWNER/REPO <ID> <DELIVERY> # full request + response dump
ssh -p 23231 code-mesh.m.bcc.sh repo webhook deliveries redeliver OWNER/REPO <ID> <DELIVERY> # replay
```

Flags on `create` / `update`: `-e/--events`, `-s/--secret`, `-a/--active`,
`-c/--content-type` (`json` or `form`), and (`update` only) `-u/--url`.

### Events

| Event string | Fires on |
| --- | --- |
| `push` | Commits pushed to any ref |
| `branch_tag_create` | A branch or tag is created |
| `branch_tag_delete` | A branch or tag is deleted |
| `collaborator` | A collaborator is added/changed |
| `repository` | Repo created / deleted / renamed |
| `repository_visibility_change` | Repo made public/private |

### Request format

Every delivery is an HTTP `POST` with these headers:

| Header | Value |
| --- | --- |
| `Content-Type` | `application/json` or `application/x-www-form-urlencoded` |
| `User-Agent` | `SoftServe/<version>` |
| `X-SoftServe-Event` | the event string (e.g. `push`) |
| `X-SoftServe-Delivery` | a UUID, unique per delivery |
| `X-SoftServe-Signature` | `sha256=<hex>` — present only when a secret is set |

The signature is `HMAC-SHA256(secret, raw_request_body)`. **Verify against the
raw bytes** you received — for JSON, the body includes a trailing newline, so
re-serializing the parsed object will not match.

Redirects are **not followed**, and the client times out at 30s (10s to connect).

### Push payload (JSON)

```jsonc
{
  "event": "push",
  "repository": {
    "id": 12,
    "name": "owner/repo",
    "project_name": "repo",
    "description": "...",
    "default_branch": "main",
    "private": false,
    "owner":   { "id": 1, "username": "alice" },
    "http_url": "https://code.bcc.sh/owner/repo.git",
    "ssh_url":  "ssh://code-mesh.m.bcc.sh:23231/owner/repo.git",
    "git_url":  "git://.../owner/repo.git",
    "created_at": "2026-01-01T00:00:00Z",
    "updated_at": "2026-06-14T00:00:00Z"
  },
  "sender": { "id": 1, "username": "alice" },
  "ref": "refs/heads/main",
  "before": "<old-sha>",
  "after": "<new-sha>",
  "commits": [
    {
      "id": "<sha>",
      "message": "full commit message",
      "title": "first line",
      "author":    { "name": "...", "email": "...", "date": "..." },
      "committer": { "name": "...", "email": "...", "date": "..." },
      "timestamp": "..."
    }
  ]
}
```

> **`commits` is capped at 20** per delivery. For a large push, diff
> `before..after` yourself if you need the full list.

### Example receiver (verify the signature)

```python
# uv run --with fastapi --with uvicorn uvicorn receiver:app
import hashlib
import hmac
import os

from fastapi import FastAPI, Header, HTTPException, Request

SECRET = os.environ["WEBHOOK_SECRET"].encode()
app = FastAPI()


@app.post("/hook")
async def hook(
    request: Request,
    x_softserve_event: str = Header(...),
    x_softserve_signature: str = Header(""),
) -> dict[str, str]:
    body = await request.body()  # raw bytes — required for a correct HMAC
    expected = "sha256=" + hmac.new(SECRET, body, hashlib.sha256).hexdigest()
    if not hmac.compare_digest(expected, x_softserve_signature):
        raise HTTPException(status_code=401, detail="bad signature")

    if x_softserve_event == "push":
        payload = await request.json()
        # ...enqueue a build for payload["repository"]["name"] @ payload["after"]...
    return {"status": "ok"}
```

### ⚠️ The SSRF wall (read this before pointing a webhook at your homelab)

The webhook HTTP client has **SSRF protection** that blocks private and internal
destinations — both when you *create* the webhook (the URL is validated) and at
*dial time* (the resolved IP is re-checked, and the validated IP is pinned to
defeat DNS rebinding). It rejects:

- loopback (`127.0.0.0/8`, `::1`), link-local (`169.254.0.0/16`, `fe80::/10`)
- all RFC1918 private space (`10/8`, `172.16/12`, `192.168/16`)
- the hostnames `localhost`, `*.localhost`
- unspecified / multicast / reserved (`0/8`, `240/4`, the TEST-NETs, `198.18/15`)
- **`100.64.0.0/10` (CGNAT) — the range NetBird and Tailscale hand out**
- non-`http`/`https` schemes

**What this means for an internal runner:** a webhook to **`code-mesh.m.bcc.sh`**
(a `.m.` mesh name → a `100.x` / private IP) fails with *"connection to private
or internal IP address is not allowed."* You can't dodge it with a public CNAME
to a private record — the IP is checked again at dial.

**The fix that fits the homelab front-door pattern:** point the webhook at a
**public** hostname that terminates publicly, then hop inward behind it —
`https://ci.bcc.sh/hook` → public hub IP → Caddy → internal runner. Public DNS →
public IP → SSRF check passes; Caddy does the private hop.

(Server-side hooks — Option A — have none of this restriction, since they run on
the box. For purely-internal triggering they're the simpler path.)

---

## Option C — Mirror out to a forge with CI

If you want the GitHub Actions / GitLab CI ecosystem, push-mirror the repo out on
every push and let *their* runners do the pipeline. This is just an Option-A hook:

```bash
#!/usr/bin/env bash
# post-receive.d/mirror-github
set -euo pipefail
git push --mirror "git@github.com:owner/${SOFT_SERVE_REPO_NAME##*/}.git" || \
  echo "soft-serve: mirror push failed" >&2
```

(Provide the `soft-serve` user a deploy key with push access to the mirror.)

---

## Recipes at a glance

1. **Push-to-deploy, same box** → `post-receive.d/` checkout + restart. No
   network, no external service.
2. **Real pipelines, self-hosted** → wrap **[nektos/act](https://github.com/nektos/act)**
   with a small receiver (see [forge-parity.md](forge-parity.md) § CI/CD): a hook or
   webhook triggers it, act runs the repo's `.github/workflows/` in Docker. (Woodpecker
   is *not* an option here — it [requires forge integration for
   OAuth](https://github.com/woodpecker-ci/woodpecker/discussions/3591) and can't be
   driven by a generic webhook; same for Drone and Gitea's `act_runner`.)
3. **Borrow GitHub Actions** → `post-receive.d/` mirror push to GitHub; pipelines
   run there. Or trigger Actions directly via a `repository_dispatch` webhook to
   the GitHub API (a public endpoint, so SSRF-safe).

---

## What Soft Serve does *not* give you

- No in-repo pipeline config, no runner, no job scheduler — bring your own.
- No build-status reporting back into Soft Serve's UI (TUI or web).
- No PR/merge-request workflow, so no "CI must pass to merge" gate. The closest
  primitive is a per-repo `pre-receive.d/` hook that rejects a push if a check
  fails (global hooks can't block — their exit code is ignored).

For most self-hosters the sweet spot is **Option A for deploys** and **Option B
(through a public front door) for anything that needs a real pipeline.**
