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

> **Getting status back:** this fork displays commit statuses (✓/✗/● on commits
> in the web UI and TUI). Whatever you trigger can report its verdict with
> `POST /api/v1/repos/{repo}/statuses/{sha}` (any write-access token) — the act
> recipe below does it out of the box. Upstream Soft Serve has no such loop.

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

## The act recipe — real pipelines on Option A (verified)

The sweet spot between "just a deploy hook" and "adopt a whole CI product":
[nektos/act](https://github.com/nektos/act) executes a repo's ordinary
`.github/workflows/*.yml` in Docker. Wrapped in a global `post-receive` hook it
gives every repo on the server real pipelines — and with this fork's commit
statuses API, verdicts land back on the commit as ✓/✗ glyphs in the web UI and
TUI. Repos stay portable: push the same repo to GitHub and the workflows run
there unchanged.

Verified end-to-end 2026-07-10 (act 0.2.89, Docker 29.5.3): push → hook →
transient systemd unit → act → status upsert on the commit. A trivial two-step
workflow completes in **~0.7s** wall with a pre-pulled runner image
(`--pull=false`); act's default image-pull check added ~9s on top.

### The pieces

**1. The runner script** — [`scripts/run-act.sh`](scripts/run-act.sh), installed
to `/usr/local/bin/run-act`. Clones the pushed repo at the SHA into a temp dir,
skips repos that have no workflows, runs `act push`, and reports a `pending` →
`success|failure` commit status (context `act`) when a token is configured.

**2. The global hook** — `$SOFT_SERVE_DATA_PATH/hooks/post-receive` (`chmod +x`):

```bash
#!/usr/bin/env bash
set -euo pipefail
# reach the user manager even when running as a system/lingering user
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"

while read -r old new ref; do
  [ "$new" = "0000000000000000000000000000000000000000" ] && continue  # ref deletion
  systemd-run --user --collect \
    --unit "ci-${SOFT_SERVE_REPO_NAME//\//-}-${new:0:8}-${RANDOM}" \
    --setenv SOFT_SERVE_DATA_PATH="${SOFT_SERVE_DATA_PATH}" \
    /usr/local/bin/run-act "$SOFT_SERVE_REPO_NAME" "$ref" "$new"
done
```

The `systemd-run` handoff matters: the hook returns to the pusher instantly, the
job gets its own journal and lifecycle, and the transient unit's clean
environment keeps git's hook variables (`GIT_DIR`, quarantine paths) from
breaking the clone inside `run-act`. The pusher sees
`remote: Running as unit: ci-…` as a receipt.

**3. Site config** — `$SOFT_SERVE_DATA_PATH/ci.env` (`chmod 600` — it holds a
token). Optional; without it act still runs, just with defaults and no status
reporting:

```bash
ACT_IMAGE=catthehacker/ubuntu:act-22.04   # or ghcr.io/catthehacker/ubuntu:act-latest
ACT_FLAGS=--pull=false                    # skip the ~9s pull check; pre-pull the image
SOFT_SERVE_API_URL=http://localhost:23232 # loopback HTTP — hooks have no SSRF wall
SOFT_SERVE_TOKEN=ss_...                   # ssh -p 23231 <host> token create ci
```

### Field notes (the flags that matter)

- **Always pass `-P ubuntu-latest=<image>`** (run-act.sh does). With no
  `~/.config/act/actrc`, act's first run wants an interactive image-size prompt,
  which hangs a headless unit.
- **`--pull=false`** once the runner image is pulled: our trivial workflow went
  from ~10s to ~0.7s, and it stops every push from hitting Docker Hub.
- **`-e event.json`** with `{"ref": …, "after": …}` makes `github.ref` /
  `github.sha` faithful inside the job (otherwise act guesses from the
  detached-HEAD clone).
- **`--env GITHUB_REPOSITORY=<repo>`** — act otherwise derives it from the
  clone's origin, leaking a server filesystem path like
  `/var/lib/soft-serve/repos/foo.git` into the job.
- **`--collect` garbage-collects finished units, including failed ones** —
  `journalctl --user -u 'ci-*'` is the run history, not `systemctl --failed`.
  Drop `--collect` if you want failed units to linger for inspection.
- The whole thing runs as whatever user Soft Serve runs as: that user needs
  **Docker access** (docker group) and, if it's a system user, **`loginctl
  enable-linger <user>`** so a user manager exists for `systemd-run --user`.

What the hook recipe doesn't give you: logs live in the journal, not a page you
can link; concurrent pushes aren't queued (each gets its own unit); `services:`,
GitHub caches, and some `github.*` context values work only partially under act.
The first two are what the daemon below adds.

### Level up: the `sprinkle-runner` daemon

`cmd/sprinkle-runner` is the same skeleton as a standalone daemon, for when you
outgrow the hook: a bounded queue with configurable concurrency, run history
(`GET /runs`, per-run log pages), and commit statuses reported automatically
(context `sprinkle-runner`, `target_url` pointing at the run's log — so the ✓/✗
glyph on a commit clicks through to why). `go build ./cmd/sprinkle-runner`, then:

```bash
sprinkle-runner \
  -clone-url 'http://localhost:23232/{repo}.git' \
  -clone-token "$(ssh -p 23231 <host> token create runner)" \
  -api-url    http://localhost:23232 \
  -public-url http://runner.internal:8977 \
  -trigger-secret "$(openssl rand -hex 32)" \
  -act-flags '--pull=false'
```

Every flag has a `SPRINKLE_*` env fallback; `-allow repo1,repo2` restricts which
repos build; `-concurrency`/`-queue`/`-keep` tune the pool and run retention.
`-concurrency` is across repos: two runs of the **same** repo never overlap
(act derives container names from the workflow and job, so they would
collide). A worker that draws a busy repo parks the job with that repo's
running worker and takes the next one, so a burst for one repo — a tag mirror
push queues one run per tag — does not idle the other workers. Before
2026-10-15 there was no such lock and live configs pinned `-concurrency 1`.

The per-repo lock is not the whole story. act names a job's container after
the workflow and the job and nothing else, so two **different** repos that
both have a workflow `ci` with a job `test` want the same container; run
together, one run's cleanup removes the other's ("No such container",
"volume is in use"). A run therefore also holds a lock per workflow name
while act runs, and a run that shares a name waits and says so in its log.
The locks are flock files in `-lock-dir` (default `<workdir>/locks`). **Two
runners on one Docker daemon must be given the same `-lock-dir`**, or they
cannot see each other.

**Artifacts** are off by default. With `-artifacts` (`SPRINKLE_ARTIFACTS=1`)
each run starts act's artifact server on its own free port, pointed at
`<run dir>/artifacts`, so `actions/upload-artifact` works in a workflow: the
run page lists what was uploaded and
`GET /runs/{repo}/{run}/artifacts/{name}.zip` downloads it. This is what
makes a red visual-regression or e2e run debuggable from the browser
(upload the diff images or traces under `if: failure()`).

- Artifacts live in the run dir, so `-keep` prunes them with the run. There
  is no size cap: a workflow that uploads a lot fills the disk 20 runs at a
  time.
- They are served as attachments with `nosniff`, never rendered inline, and
  are shown to whoever may see the run (below). Don't upload secrets.
- The one exception is an artifact named `preview` on a run of a jj change
  in progress: the runner serves the files in it as a site, at
  `/preview/{repo}/{run}/{grant}/`, to whoever holds a grant for that one
  preview, in a sandboxed origin of its own. See
  [docs/jj.md](docs/jj.md), "A preview of a site, per change".
- act's server listens on the host for the length of the run and takes
  uploads without auth. `-artifact-addr` (`SPRINKLE_ARTIFACT_ADDR`) pins the
  address it binds and advertises to job containers, e.g. the Docker bridge
  IP; the default is act's (the host's outbound IP).
- Without `-artifacts`, an `upload-artifact` step fails. A workflow that must
  run on both kinds of runner wants `continue-on-error: true` on it.

Trigger it from the same global hook, minus the systemd-run:

```bash
curl -fsS -X POST http://localhost:8977/trigger \
  -H "X-Runner-Secret: $SECRET" -H 'Content-Type: application/json' \
  -d "{\"repo\":\"$SOFT_SERVE_REPO_NAME\",\"ref\":\"$ref\",\"sha\":\"$new\"}"
```

Or, when the runner lives off-box behind a public front door, register a Soft
Serve **webhook** against its `/webhook` endpoint (`-webhook-secret`, HMAC
verified per the format above — and remember the SSRF wall: the webhook URL must
resolve public).

#### When the runner stops mid-run

A run always gets an ending, so a commit is never left showing "running":

- **Stopped normally** (`systemctl stop`, a restart, Ctrl-C): the run in
  flight is killed and reported as `error`, "run interrupted (runner
  stopped)". Jobs still waiting in the queue are dropped without being
  started; nothing was reported for them, so push again (or re-trigger) to
  build those commits.
- **Killed outright** (a crash, the OOM killer, a power cut): the next start
  finds the run dirs that have no result, gives each one a result and a
  closing line in its log, and reports `error` for it. It first asks the forge
  whether that run is still the pending one for its commit, and leaves the
  status alone if a later run has reported since.

#### Who can see a run

A run's log and artifacts can hold whatever the repository holds, so the
runner shows a run only to someone the forge would let read the repository.
Everyone else gets the answer a run that does not exist gets, and `GET /runs`
lists only what the visitor may see. There are two ways in:

- **The repository is readable by anyone.** The runner asks the forge
  (`-api-url`), with no credentials, whether the repository exists, and
  remembers the answer for a minute. Runs of public repositories need nothing
  else.
- **A run grant.** For a repository an anonymous visitor cannot read, the
  forge attaches a short-lived grant to the status link whenever it hands the
  status to someone who may read the repository. The runner checks the grant,
  swaps it for a cookie scoped to that one repository, and redirects to the
  clean address. A grant lasts an hour and names one repository; it is not a
  login, and the visitor's forge token never reaches the runner, which is the
  point: the runner is the machine that executes workflow code.

Grants need one shared secret, set on both sides:

```bash
SECRET=$(openssl rand -hex 32)

# the runner
sprinkle-runner ... -api-url http://localhost:23232 \
  -public-url https://ci.example.com -grant-secret "$SECRET"
```

```yaml
# the forge's config.yaml (or SOFT_SERVE_STATUSES_RUNNER_URL / _GRANT_SECRET)
statuses:
  runner_url: "https://ci.example.com"   # the runner's -public-url
  grant_secret: "<the same secret>"
```

`runner_url` is there so grants are only attached to links that point at your
runner: a status can carry any `target_url`, and a grant should not travel to
wherever one happens to point.

With more than one runner for a forge (a fallback on another machine, say),
give every runner the same secret and list each one's `-public-url`:

```yaml
statuses:
  runner_url: "https://ci.example.com, http://fallback.internal:8977"
```

#### Reading a log without going to the runner

The forge can fetch a run's log itself and hand it to anyone who may read the
repository. Nothing but the forge has to reach the runner, and no grant ever
leaves the server.

With logs, the history of checks and artifacts all served by the forge, the
runner's own pages are optional. A runner that only the forge can reach still
gives every reader everything, and the "details" link on a status is then just
a link that does not open for them.

```bash
# over SSH: the log of HEAD's run, or of any revision
ssh -p 23231 git.example.com repo status myrepo --log
ssh -p 23231 git.example.com repo status myrepo main --follow   # until the run finishes

# over HTTP, with a token that can read the repository
curl -H "Authorization: token $TOKEN" \
  "https://git.example.com/api/v1/repos/myrepo/statuses/$SHA/log"
```

- **`--follow` on a push that is still queued** waits for the run to start
  (a commit has no status until its run does), for up to 20 minutes, then
  follows it. Without `--follow` such a commit has no log yet and the command
  says so.
- **In the web UI**, the "Checks" box on a commit's page has a "show log"
  toggle for every status whose log the forge can fetch. The log opens in
  place, grouped into jobs and steps, and follows a run that is still going.
  The same grouping is available as JSON with `?format=steps`.
- **The CI tab** on a repository's page lists every check reported for any of
  its commits, newest first, each with its commit and the same log toggle. It
  appears once a repository has had a check reported. The list is
  `GET /api/v1/repos/{repo}/checks` and comes from the statuses the forge
  stores, so it works with any reporter, not only sprinkle-runner.
- **Artifacts** a run uploaded are listed with its log in the web UI and
  download through the forge:
  `GET /api/v1/repos/{repo}/statuses/{sha}/artifacts` lists them and
  `.../artifacts/{name}` is the file, always as an attachment.
- `--context NAME` (`?context=NAME`) picks the status when more than one of a
  commit's statuses has a log.
- `?offset=N` skips the first N bytes, and the `X-Status-State` header carries
  the status's state. To follow a run, keep asking from the number of bytes you
  have until the state is no longer `pending`.
- Over SSH the log is printed with colours kept and every other terminal
  control sequence removed. A workflow decides what its log says; it should not
  get to drive your terminal.
- The forge fetches only from the runners in `runner_url`, whatever a status's
  link says, and does not follow redirects.

If the forge cannot reach a runner at the address its links use (the links go
through a reverse proxy the forge's network cannot see, say), give the address
to fetch from after an `=`:

```yaml
statuses:
  runner_url: "https://ci.example.com=http://10.0.0.5:8977"
```

Things to know:

- **Scripts** get the same links from `GET /api/v1/repos/{repo}/statuses`.
  With a token that can read the repository, the `targetUrl` already carries
  the grant, so `curl "$targetUrl&raw=1"` works. `?raw=1`, `?partial=1` and
  artifact downloads are answered in place; only the full page redirects.
- **Over SSH**, `ssh <forge> repo status <repo> [revision]` prints the same
  statuses for whoever your key says you are, with the grant already on the
  runner link. No token needed:

  ```bash
  ssh -p 23231 git.example.com repo status myrepo main
  # 2b52c16655f54ca8d2aa9270b08049944e9cfb02 success
  # success	sprinkle-runner	act: workflows passed	https://ci.example.com/runs/…?grant=…
  ```
- **A link with a grant in it is a key for an hour.** Anyone you paste it to
  can read that repository's runs until it expires. The address the page
  redirects to is safe to share: it works only for people who can already
  see the run.
- **An open log page stops updating when the grant expires.** Go back to the
  commit on the forge and click through again.
- **Without `-grant-secret`** only runs of repositories anyone can read are
  shown. **Without `-api-url`** nothing is shown, because the runner has
  nobody to ask.
- **`-runs-public`** (`SPRINKLE_RUNS_PUBLIC=1`) switches all of this off and
  shows every run to anyone who can reach the listener. That is what every
  version before this one did; keep it only where the listener itself is
  private and every repository's logs are fit for everyone on that network.
- `POST /trigger` and `POST /webhook` keep their own secrets and are not
  affected.

#### Logs from other services (log sources)

The log relay is not specific to sprinkle-runner. The forge decides whether it
can fetch a status's log by one thing only: the status's `target_url` is at or
below an address listed in `statuses.runner_url`. Which service posted the
status, and under which context, does not matter. So anything that reports a
commit status (a deploy service, a linter, another CI system) can have its log
shown on the commit page, in the CI tab and by `repo status --log`, if it
meets this contract:

1. **Post a status** with `POST /api/v1/repos/{repo}/statuses/{sha}` and a
   `target_url` under an address the operator lists in `statuses.runner_url`
   (`LINK`, or `LINK=FETCH` when the forge reaches the service at another
   address than readers do).
2. **Serve the log**: `GET <target_url>?raw=1&grant=...` answers `200` with the
   log as plain text. It may honour `Range: bytes=N-` (answer `206`) or ignore
   it and send the whole log. ANSI colours are kept; a log in act's format is
   grouped into jobs and steps, anything else is shown as plain lines.
3. **Verify the grant.** The `grant` parameter is
   `<expiry unix seconds>.<hex HMAC-SHA256>`, keyed with
   `statuses.grant_secret`, over the text
   `sprinkle-run-grant/v1\n<length of repo>\n<repo>\n<expiry>`. It names the
   repository whose reader the forge is fetching for. Refuse (404) unless it is
   genuine, unexpired, and for the repository the requested log belongs to.
   `pkg/cigrant` is the reference; it is about twenty lines in any language.
4. **Optionally list artifacts**: `GET <target_url>/artifacts` answers
   `{"artifacts":[{"name":"...","size":123}]}` and `<target_url>/artifacts/<name>`
   the file. A 404 means no artifacts.

Step 3 is what keeps logs private, and it is the service's job, not the
forge's. The forge checks that the caller may read the repository the status
is on, but the link in a status is chosen by whoever posted it. A service that
ignores the grant will hand any of its logs to anyone who can post a status on
any repository and point it at that log. Leave the check out only for a
service whose logs are already open to everyone who can reach the forge.

The service does not need to know which repositories are public. Every link
the forge hands out under a listed address carries a grant, for public
repositories too, so a service can ask for one on every request and the
"details" link still opens.

Two more things to know before adding a source:

- Every source for a forge shares the one grant secret, and sees the grants
  the forge sends it. List only services you run.
- The forge fetches only from the configured addresses, never from wherever a
  status link points, and does not follow redirects.

---

## Branch protection — require green CI to push (verified)

The "CI must pass to merge" gate, with zero server code: a **per-repo**
`pre-receive.d/` hook (the one hook type whose exit code can block a push)
that queries the commit-statuses API for the pushed tip and rejects unless the
overall state is `success`. With the act recipe or sprinkle-runner reporting
statuses, this closes the PR-shaped loop: push a branch → CI runs → merge →
push main → the gate checks the verdict.

Verified end-to-end 2026-07-11: no-status and failing pushes rejected (the
pusher sees why, inline), green fast-forward and green `--no-ff` merge
accepted, other refs untouched.

**Install** — [`scripts/pre-receive-require-ci.sh`](scripts/pre-receive-require-ci.sh) into the repo you want protected:

```bash
install -m 755 scripts/pre-receive-require-ci.sh \
  "$SOFT_SERVE_DATA_PATH/repos/<repo>.git/hooks/pre-receive.d/require-ci"
```

Configuration comes from the same `$SOFT_SERVE_DATA_PATH/ci.env` the act
recipe uses (`SOFT_SERVE_API_URL`, `SOFT_SERVE_TOKEN` — the token is needed so
the gate can read statuses on private repos), plus optional env in the hook's
environment or `ci.env`:

- `PROTECTED_REFS` — space-separated refs to gate (default `refs/heads/main`).
- `REQUIRED_CONTEXT` — require one specific status context (e.g.
  `sprinkle-runner`) instead of the overall verdict.
- `BYPASS_USERS` — space-separated usernames allowed through ungated
  (matched against `SOFT_SERVE_USERNAME`).

**Semantics worth knowing:**

- A `--no-ff` merge produces a tip CI never saw. The gate handles it: if the
  pushed tip has no green status, it checks the tip's **second parent** (the
  merged-in branch head) — so both fast-forward and merge-commit flows work
  without re-running CI. Squash-merges produce a genuinely new commit, so
  they're rejected until CI has seen that exact SHA.
- Statuses can only be posted for commits the server already has — so the flow
  is push the branch (CI runs on it), then merge and push the protected ref.
  A brand-new commit pushed straight to `main` is always rejected; that's the
  point.
- Per-repo `.d/` scripts are recreated empty when a repo is deleted and
  re-created — re-install the gate after recreating a repo.

**Installed on this repo (code-public, 2026-08-13).**
`refs/heads/main` of `natorinator/soft-serve-with-sprinkles` is gated, with
`REQUIRED_CONTEXT="sprinkle-runner"` so the verdict has to come from the
runner rather than from any status that happens to be green. Config lives in
`/var/lib/soft-serve/ci.env` (mode 0600, owned by `soft-serve`, carrying a
read token because the repo is private); the hook is
`…/repos/natorinator/soft-serve-with-sprinkles.git/hooks/pre-receive.d/require-ci`.

Day-to-day this means **`main` can no longer take a commit CI has not already
seen**. The flow is: push the work to a branch, let the runner go green on that
exact SHA, then fast-forward `main` and push. A run currently takes ~20 minutes
with jobs serialised.

If the runner is down or wedged and `main` must move anyway, the escape hatch
is on the server, not in git: either add the pusher to `BYPASS_USERS` in
`ci.env`, or `chmod -x` the `require-ci` hook, push, and restore it. Both need
root on code-public, which means `incus exec code-public` from delphi.

---

## Recipes at a glance

1. **Push-to-deploy, same box** → `post-receive.d/` checkout + restart. No
   network, no external service.
2. **Real pipelines, self-hosted** → the **verified act recipe above**: global
   hook + [`scripts/run-act.sh`](scripts/run-act.sh), verdicts landing on commits
   via the statuses API. (Woodpecker is *not* an option here — it [requires forge
   integration for OAuth](https://github.com/woodpecker-ci/woodpecker/discussions/3591)
   and can't be driven by a generic webhook; same for Drone and Gitea's `act_runner`.)
3. **Borrow GitHub Actions** → `post-receive.d/` mirror push to GitHub; pipelines
   run there. Or trigger Actions directly via a `repository_dispatch` webhook to
   the GitHub API (a public endpoint, so SSRF-safe).
4. **Publish release artifacts** → goreleaser custom publisher (or any CI job)
   `curl -T`s binaries onto a tag's release: see
   [forge-parity.md § Publishing from goreleaser](forge-parity.md) for the
   verified snippet.
5. **Require green CI on main** → the **branch protection recipe above**:
   per-repo `pre-receive.d/` + the statuses API.

---

## What Soft Serve does *not* give you

- No in-repo pipeline config, no runner, no job scheduler — bring your own
  (the act recipe above is exactly that).
- Build-status reporting *does* exist in this fork (statuses API + glyphs), but
  there's no log storage or run pages yet — logs stay wherever the runner puts
  them (the journal, for the act recipe).
- No PR/merge-request workflow — merging is `git merge && git push`. The
  "CI must pass to merge" gate *does* exist though: the branch-protection
  recipe above blocks pushes to protected refs until CI is green.

For most self-hosters the sweet spot is **Option A for deploys** and **the act
recipe for real pipelines** (Option B through a public front door only if the
runner must live off-box).
