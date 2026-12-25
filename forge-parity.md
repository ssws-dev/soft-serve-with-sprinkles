# Forge parity — the plan

What it would take to bring Soft Serve closer to the "real" forges (GitHub, Gitea/Forgejo)
**without losing what makes it Soft Serve**: one binary, SSH-first, terminal-friendly, a thin
additive layer over upstream.

The governing idea: **be a great Git server with a great window into it — orchestrate the rest.**
Where GitHub builds a feature *in*, we prefer to (a) derive it from data already in git, (b) lean
on an existing OSS tool, or (c) add only the thin integration surface (an API endpoint, a tab)
that lets an external tool report back.

## Non-goals

- **No built-in CI runner.** Executing arbitrary workloads is a different product with a different
  security posture. We trigger and *display* CI; we never run it in-process. (See [ci.md](ci.md).)
- **No GitHub-style pull requests** (for now). A merge queue, review threads, and branch
  protection is the single biggest source of forge complexity. Parked — see § PR-shaped things.
- **No parallel data layers.** Every feature reuses `pkg/backend` + `pkg/git` + existing auth,
  same as the TUI and web UI already do.

---

## Gap analysis

| Forge feature | Soft Serve today | The sprinkles answer | Cost |
| --- | --- | --- | --- |
| Repo browse / diffs / blame | ✅ TUI + web UI (Phases 1–4) | done | — |
| Webhooks | ✅ (push, branch/tag, repo events) | done | — |
| LFS | ✅ upstream | done | — |
| **Releases** | ❌ (tags only) | derive from annotated tags; `git archive` downloads; artifacts later | S–M |
| **CI status on commits** | ❌ | small write API + badge in web/TUI; external runner reports in | M |
| **CI execution** | ❌ (by design) | **act** in a sidecar runner, triggered by hook/webhook | M (glue) |
| **Issues** | ❌ | **git-bug** (issues stored *in* the repo); read-only web rendering | M–L |
| Pull requests | ❌ | parked; cheap "compare view" gives most of the read value | L (parked) |
| Archive download (tar.gz/zip) | ❌ | `git archive` endpoint | S |
| Raw file serving | ❌ (API returns JSON blobs) | `/raw/` endpoint beside the API | S |
| Code search (cross-repo) | ❌ (in-repo done in TUI) | later; per-repo `git grep` API first | M |

---

## Releases

### v1 — releases are just annotated tags (no new storage)

A release in v1 is **derived entirely from data already in git**: an annotated tag's name,
message (rendered as markdown release notes), tagger, date, and target commit. This works
retroactively for every existing repo and costs zero storage or schema.

- `GET /api/v1/repos/{repo}/releases` — annotated tags, newest first (lightweight tags listed
  bare, without notes).
- `GET /api/v1/repos/{repo}/archive?ref=&format=tar.gz|zip` — streamed `git archive`, honoring
  the same visibility/auth rules as every other endpoint. This is the "Download source" button
  and independently useful (`curl`-able from scripts — terminal-friendly parity).
- Web UI: a **Releases** tab (tag list → notes + download links). TUI: the existing refs view
  already shows tags; optionally render the tag message in a detail pane.

Anyone using **goreleaser** or `git tag -a` today gets a Releases page for free.

### v2 — uploadable artifacts — ✅ shipped

- `PUT /api/v1/repos/{repo}/releases/{tag}/assets/{name}` — token-auth'd, write access required;
  404 for tags that don't exist; re-uploading a name replaces it. Files land in
  `$SOFT_SERVE_DATA_PATH/releases/<repo>.git/<tag>/` (backed up with the data dir, like hooks and
  LFS). Size cap: `releases.max_asset_size` in config.yaml (default 512 MiB,
  `SOFT_SERVE_RELEASES_MAX_ASSET_SIZE` env) — over-cap uploads get 413. Tag and asset names must
  be single safe path segments (no separators, no leading dots) — anything else is rejected 400.
- `GET …/assets/{name}` — streamed download under normal read rules; the releases list carries
  `assets: [{name, size}]` and the web UI Releases tab renders an Assets section per release.
- Assets follow the repository: deleting it removes them, renaming it moves them, and a new
  repository never inherits assets left under its name. Assets from the first layout
  (`releases/<repo>/<tag>/`) are moved on server start.

#### Publishing from goreleaser (verified recipe)

goreleaser needs no Soft Serve support — its [custom
publishers](https://goreleaser.com/customization/publishers/) run a command per artifact.
Verified end-to-end 2026-07-10 (goreleaser v2): `goreleaser release --clean` built, archived,
and published two platform archives + the checksums file straight onto the Releases tab.

```yaml
# .goreleaser.yml
release:
  disable: true # no GitHub/GitLab — Soft Serve is the destination
publishers:
  - name: soft-serve
    checksum: true # include the checksums file
    cmd: >-
      curl -fsS -T "{{ .ArtifactPath }}"
      -H "Authorization: token {{ .Env.SOFT_SERVE_TOKEN }}"
      "{{ .Env.SOFT_SERVE_URL }}/api/v1/repos/{{ .Env.SOFT_SERVE_REPO }}/releases/{{ .Tag }}/assets/{{ .ArtifactName }}"
```

```bash
# one-time: a token with write access to the repo
export SOFT_SERVE_TOKEN=$(ssh -p 23231 <host> token create goreleaser)
export SOFT_SERVE_URL=https://code.example.com   # your Soft Serve base URL
export SOFT_SERVE_REPO=owner/repo

git tag -a v1.0.0 -m "Release notes here"   # the annotated tag IS the release
git push origin main --tags                 # tag must exist server-side before publishing
goreleaser release --clean
```

Uploads land next to the tag-derived release notes; anything over `releases.max_asset_size`
is refused with 413. The same `curl -T` line works from any CI job — including an act workflow
run by the [sprinkle-runner](ci.md) (publish on tag push, closing the release loop).

---

## CI/CD — leverage `act`, add only the feedback loop

[ci.md](ci.md) already covers the *trigger* side (hooks, webhooks, mirror-out). What's missing is
**execution without adopting a whole forge** and **status coming back**. Plan: use
[nektos/act](https://github.com/nektos/act) as the engine, and build only the thin glue around it.

### Why act

- Executes standard `.github/workflows/*.yml` in Docker — repos stay **portable**: push the same
  repo to GitHub and the workflows just run there. No bespoke pipeline dialect to invent or learn.
- Whole ecosystem of existing actions; single Go binary + Docker on the runner box.
- CLI-driven and headless — trivially wrapped by a hook or a small daemon.

Honest limits: needs Docker where it runs; GitHub-hosted niceties (some services/caching, GitHub
context values) work partially; runner images differ from GitHub's unless you pull the big ones.

### Why not the others (checked July 2026)

| Tool | Verdict |
| --- | --- |
| **Woodpecker CI** | ❌ Maintainers [explicitly won't support generic git servers](https://github.com/woodpecker-ci/woodpecker/discussions/3591) — it needs a forge for OAuth2, not just webhooks. Adopting it means writing a Woodpecker "forge addon" for Soft Serve: more surface than our own glue. |
| **Gitea `act_runner` / Forgejo runner** | ❌ Speaks Gitea's runner-registration protocol to a Gitea server; can't be pointed at a generic webhook. |
| **Laminar** | ◑ Genuinely minimal and hook-friendly, but jobs are bespoke shell scripts — no workflow-file ecosystem, no portability story. Fallback if act feels too heavy. |
| **adnanh/webhook** | ◑ Great *glue* (HTTP → shell), no pipeline semantics. Useful in v0 below. |
| **Jenkins / Buildbot / Concourse** | ❌ Against the spirit. |

### v0 — zero new Soft Serve code — ✅ validated 2026-07-10

Global `post-receive` hook (fire-and-forget, full network access, no SSRF wall) hands off to a
transient `systemd-run` unit so the hook returns instantly; the unit runs
[`scripts/run-act.sh`](scripts/run-act.sh), which clones the pushed SHA to a temp dir, runs
`act push`, and reports the verdict through the v1 statuses API below. Verified end-to-end on a
live instance (act 0.2.89): success and failure runs both observable in `journalctl --user -u
'ci-*'`, ✓/✗ landing on the commit, ~0.7s wall for a trivial workflow with a pre-pulled runner
image. The hook, config, and field notes (required `-P` image mapping, `--pull=false`, faithful
`github.*` context via a synthetic event payload) live in [ci.md](ci.md) § the act recipe.

### v1 — commit statuses: the one feature that belongs *in* Soft Serve — ✅ shipped

The runner stays outside; Soft Serve gains the small, GitHub-shaped **write** endpoint that lets
any external system report in (act glue, a Jenkins job, a human with curl):

- `POST /api/v1/repos/{repo}/statuses/{sha}` — token auth, write access.
  Body: `{state: pending|success|failure|error, context, description, target_url}`.
  Multiple contexts per commit, latest-per-context wins (GitHub semantics).
- `GET /api/v1/repos/{repo}/statuses?sha=` — read side.
- Storage: one new `commit_statuses` table via an **additive migration** in `pkg/db/migrate` —
  our first DB touch; additive migration files merge cleanly with upstream.
- Display: ✓/✗/● glyph on commits in the web UI log + commit page detail (with `target_url`
  links); same glyph in the TUI log tab and the Activity feed.

This endpoint is deliberately compatible in *shape* with GitHub's commit-status API so existing
CI tooling patterns translate directly.

### v2 — the runner sidecar (`cmd/sprinkle-runner`) — ✅ shipped

A small Go daemon that closes the loop, exactly as planned:

1. Receives a trigger — `POST /trigger` from the post-receive hook (internal, simplest) **or** a
   Soft Serve webhook to `/webhook` with HMAC verification (through a public front door, per the
   SSRF wall in ci.md).
2. `POST … pending` → shallow-fetch the repo at the SHA (access token as the basic-auth user) →
   `act push` with a faithful synthetic event → capture combined log + exit code.
3. `POST … success|failure|error` with `target_url` pointing at its own log page (`GET /runs`,
   `GET /runs/{id}`; last N runs kept on disk).

Bounded queue, configurable concurrency, per-repo allowlist; ~600 lines of glue — the pipeline
semantics all live in act. Setup and caveats (no auth on log pages; bind internal) in
[ci.md](ci.md) § sprinkle-runner.

---

## Issues — git-bug, not a tracker of our own

[git-bug](https://github.com/git-bug/git-bug) stores issues, comments, and identities as objects
in the repo itself (under `refs/bugs/*`), pushed and pulled like any other ref — **through Soft
Serve today, unmodified**. It ships a CLI, a full TUI, and a local web UI, all offline-first.
That is about as terminal-native as issue tracking can get, and the server stores nothing new.

The sprinkle is **read-only rendering**: git-bug is Go, so `pkg/web/api.go` can import its
entities packages and read `refs/bugs/*` straight from the bare repo — an Issues tab in the web
UI (list, thread view) and later a count/summary in the TUI. Writing stays in git-bug's own
excellent tools; contributors without it just see the rendered threads.

### Spike findings (2026-07-09) — verdict: **go**

Validated against a bare mirror clone with real git-bug data (Forge task "Spike git-bug Go
library against a bare repo"):

- **Bare repos work directly.** `repository.OpenGoGitRepo(barePath, "git-bug", nil)` +
  `bug.ReadAll(repo)` streams every bug; `.Compile()` yields a `Snapshot` with `Status`, `Title`,
  `Author`, `CreateTime`, `EditTime()`, `Labels`, and `Comments[{Author, Message}]` — everything
  the API needs, no worktree, no cache layer.
- **Fast enough to skip caching at first**: 100 bugs with comments read in ~13 ms (2 bugs:
  1.5 ms). The ref-hash cache in the API task is an optimization, not a prerequisite.
- **Not quite read-only**: the first read lazily creates lamport clock files at
  `<bare-repo>/git-bug/clocks/{bugs-create,bugs-edit}`. Harmless inside Soft Serve's own data
  dir, but the API layer should tolerate that write failing (read-only mounts).
- We bypass git-bug's `RepoCache` entirely — that's the layer with lock files and cache builds —
  so concurrent web reads don't contend.
- **go.mod**: git-bug v0.10.1 carries `replace github.com/willf/bitset => bits-and-blooms/bitset`
  which the fork's go.mod must mirror (same reason `go install git-bug@latest` fails — build the
  CLI from source). Dep skew: git-bug pins go-git v5.13 while we're on v5.18 — Go resolves to
  v5.18, needs a compile check in the API task. Marginal binary-size cost should be single-digit
  MB (a spike binary linking the whole read path is 26 MB, most of it go-git we already ship).
- **License — decided (2026-07-09): GPL is fine.** git-bug is **GPL-3.0**; importing it makes
  the distributed `soft` binary GPL-3.0 (MIT upstream + GPL dep combine fine, and copyleft
  matches this project's licensing stance).
- Test-fixture recipe: `git-bug user new/bug new --non-interactive` in a scratch repo, then
  `git clone --mirror` — `refs/bugs/*` and `refs/identities/*` travel with the mirror.

---

## PR-shaped things (the cheap 80%, mostly shipped)

- **Compare view** — ✅ shipped. `GET /api/v1/repos/{repo}/compare?from=&to=` (commits between +
  merge-base three-dot diff in the `/commit` shape) and the Compare tab in the web UI. The read
  half of a PR.
- **Branch protection** — ✅ shipped as a recipe.
  [`scripts/pre-receive-require-ci.sh`](scripts/pre-receive-require-ci.sh) (per-repo
  `pre-receive.d/`) rejects pushes to protected refs unless the statuses API reports green for
  the tip — or, for `--no-ff` merge commits, its merged-in parent. Verified; setup in
  [ci.md](ci.md) § Branch protection. The "CI must pass to merge" gate without PR machinery.
- **Reviews** — ✅ shipped read-only. `pkg/gitappraise` (fingerprint-cached reads, shaped after
  `pkg/gitbug`), `GET /api/v1/repos/{repo}/reviews[?state=open|submitted|all]` +
  `/reviews/{revision}`, and two UI surfaces: the full thread (state/verdict badges, nested
  comments with inline-location tags, `git appraise` footer) on the reviewed commit's page, and
  a banner on the compare view when a review requests exactly that comparison. Writing stays in
  git-appraise's CLI. Spike findings (2026-07-11, verdict go) below:
  [git-appraise](https://github.com/google/git-appraise) stores code review in git notes
  (`refs/notes/devtools/{reviews,discuss,ci,analyses}`) the way git-bug stores issues.
  Findings:
  - **Import**: `go get github.com/google/git-appraise@latest` adds one line to go.mod (its only
    dependency is `golang.org/x/sys`); builds and vets clean against this fork. No replace
    directives (easier than git-bug).
  - **Refs**: `git push origin 'refs/notes/devtools/*:refs/notes/devtools/*'` flows through Soft
    Serve unmodified, like any ref.
  - **Read path**: `repository.NewGitRepo(bareRepoPath)` + `review.ListAll(repo)` works directly
    on the server's bare repos. It shells out to git and is **purely read-only** — no lock
    files, no lazily-written clock files (cleaner than git-bug on that front).
  - **Perf**: `ListAll` on 51 reviews ≈ **6ms**, and its `Summary` already includes the full
    comment threads — enough for both list and thread UI without per-review `Get` (~10ms each,
    only needed for CI/robot reports).
  - **Risk**: upstream is dormant (last release 2021, last commit Aug 2023). Acceptable: the
    dep surface is tiny, we only *read* an on-disk format that has been stable since ~2015, and
    Apache-2.0 permits vendoring or forking if it ever bit-rots.
  - **CLI wrinkles** for docs: `git appraise request` wants full ref names
    (`-source refs/heads/feature -target refs/heads/main`); reviews are keyed by the reviewed
    revision (commit SHA); `submitted` derives from target-ref containment.

  Integration shape for the follow-up task: `pkg/gitappraise` mirroring `pkg/gitbug`
  (fingerprint cache keyed on the two notes refs), `GET /api/v1/repos/{repo}/reviews` +
  `/reviews/{revision}`, and reviews surfaced on the compare view / commit pages with a
  copyable `git appraise` footer.
- **Merge button** — stays parked, deliberately. Server-side merges (conflicts, ff policy, hook
  re-entry) are the single biggest source of forge complexity. The Soft Serve way to merge is
  `git merge && git push`; a copyable merge command on the compare page is the planned
  terminal-friendly affordance, and the branch-protection gate checks the result.

---

## Proposed phases (continuing SPRINKLES.md)

| Phase | What | Size | Depends on |
| --- | --- | --- | --- |
| **6** | Releases v1: releases-from-tags API + archive download + raw endpoint; web Releases tab | M | — |
| **7** | Commit statuses: write/read API, migration, web + TUI display | M | — |
| **8** | `sprinkle-runner` sidecar wrapping act (after the v0 hook recipe proves it out) | M | 7 |
| **9** | Releases v2: artifact upload + storage; goreleaser custom-publisher recipe | M | 6 |
| **10** | git-bug spike → read-only Issues tab in web UI | M–L | spike |
| — | Compare view (slots anywhere the web UI wants a boost) | S–M | — |
| — | Phase 5 from SPRINKLES.md (web write actions) remains open, independent | M | — |

Divergence budget check: 6, 9, and the compare view are pure new-endpoint work (existing
pattern); 7 adds our first migration (additive file, low merge risk); 8 is a separate binary that
doesn't touch upstream at all; 10 adds a Go dependency — the spike decides if it's worth it.
