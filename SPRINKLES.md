# 🍦 Soft Serve with Sprinkles — design notes

How this fork is built and why: where the additions live in the tree, the JSON
API, the web UI, skinning and tenants, and the phase-by-phase record of what
shipped. For what the project is and how to run it, start with the
[README](README.md).

Two batches of sprinkles sit on top of [Charm's **Soft Serve**](https://github.com/charmbracelet/soft-serve):

1. **A richer SSH/TUI experience**: fuzzy file finder, content search, repo stats, an activity feed.
2. **A web interface and forge features**: React + Vite + TailwindCSS, embedded into the **same
   single binary** and served alongside the existing Git-over-HTTP endpoints.

The rule throughout: stay an *additive* layer, and never lose the "one binary, `scp` it to a
box, done" deployment story.

---

## Relationship to upstream

Upstream was archived on 2026-10-26 with v0.12.4 as its last release and a notice that no further
security updates will be applied. This fork carries everything up to that release and is
maintained from here on: fixes, including security fixes, now originate in this repository.

| Remote     | URL                                                               | Purpose                                   |
| ---------- | ----------------------------------------------------------------- | ----------------------------------------- |
| `origin`   | `https://ssws.dev/ssws/soft.git`                                  | The project's home, hosted on itself       |
| `github`   | `https://github.com/ssws-dev/soft-serve-with-sprinkles.git`       | Mirror, for discovery and the fork network |
| `upstream` | `https://github.com/charmbracelet/soft-serve.git`                 | Frozen; kept for history and comparison    |

Upstream rewrote its commit hashes before archiving. The two histories were joined with an
`ours` merge (`b36c4ddb`), so `git log upstream/main..main` is exactly what this fork adds.
Keeping changes additive and isolated in new packages (below) made tracking upstream cheap, and
still keeps the original code easy to tell from the additions.

---

## Design principles

- **Single binary, always.** The web UI is compiled in via `go:embed` (already used in
  `pkg/db/migrate`). `go build ./cmd/soft` must keep producing one self-contained executable.
- **Additive, not invasive.** Prefer *new* packages/files over editing upstream ones. The only
  upstream touch-point we *need* is registering new routes/controllers in `pkg/web`'s `NewRouter`.
- **Its own module path.** The module is `ssws.dev/soft`. It stayed
  `github.com/charmbracelet/soft-serve` while upstream was alive, so merges did not churn; with
  upstream archived there is nothing left to merge, and the old path made `go install` fetch
  upstream instead of this fork.
- **Reuse the backend.** The web API is *not* a new data layer — it's another front-end over the
  existing `pkg/backend` + `pkg/git`, the same code the TUI and Git-HTTP server already use.
- **Respect existing auth.** Web access control reuses `pkg/access` and `pkg/web/auth.go`
  (access tokens / public-vs-private repo rules) — no parallel permission system.

---

## How Soft Serve is laid out (and where sprinkles go)

Soft Serve is one backend with several front-ends. We're adding a fourth.

```
                         ┌─────────────────────────────────────────┐
                         │              pkg/backend                 │
                         │   repos · users · access · settings      │
                         │   (over pkg/git, pkg/store/db)           │
                         └───────────────┬─────────────────────────┘
            ┌────────────────┬───────────┼───────────────┬────────────────────┐
            │                │           │                │                    │
      ┌─────▼─────┐   ┌──────▼─────┐  ┌──▼───────┐  ┌─────▼───────┐    ┌───────▼────────┐
      │  pkg/ssh  │   │ pkg/daemon │  │ pkg/web  │  │  pkg/web    │    │  ✨ pkg/webui  │
      │  TUI+git  │   │  git://    │  │ git/HTTP │  │  (NEW api)  │    │  (NEW SPA)     │
      │ pkg/ui    │   │  :9418     │  │ LFS      │  │  /api/v1/*  │    │  React assets  │
      │  :23231   │   │            │  │ :23232   │  │  :23232     │    │  :23232        │
      └───────────┘   └────────────┘  └──────────┘  └─────────────┘    └────────────────┘
         sprinkle #1                       the existing HTTP server gains two new controllers
       (TUI features)                                     sprinkle #2 (web)
```

Current default listeners (`pkg/config`): SSH `:23231`, Git daemon `:9418`, HTTP `:23232`,
stats `localhost:23233`. The web UI + API ride on the **existing HTTP server (`:23232`)** — no new
port, no new daemon.

---

## Sprinkle #2 — the web interface

### Stack

React + Vite + TypeScript + TailwindCSS (+ a small data layer — TanStack Query — and a router).
Vite gives us fast dev + a tiny static `dist/` that embeds cleanly. Yes to the plan in the brief.

### Layout

```
web/                       # the Vite app (NOT a Go package; node_modules lives here)
  package.json
  vite.config.ts           # build.outDir -> ../pkg/webui/dist ; dev proxy /api -> :23232
  tailwind.config.ts
  src/

pkg/webui/                 # NEW Go package
  embed.go                 # //go:embed all:dist   -> var Dist embed.FS
  handler.go               # serves embedded assets; SPA fallback to index.html
  dist/                    # build output (committed placeholder so `go build` always works)

pkg/web/api.go (or pkg/api/)  # NEW JSON API controller, mounted in NewRouter
```

**Why `dist` lives under `pkg/webui/`:** `go:embed` can't reach paths outside its own package
directory (no `..`), so Vite must emit the bundle *into* the Go package that embeds it.

### Wiring into the existing router

`pkg/web/server.go`'s `NewRouter` currently does:

```go
HealthController(ctx, router)   // /livez /readyz
GitController(ctx, router)      // /{repo}/info/refs, git-upload-pack, LFS, go-get, ...
router.PathPrefix("/").HandlerFunc(renderNotFound)
```

We add two controllers, ordered so Git keeps priority and the SPA is the *last* resort:

```go
HealthController(ctx, router)
GitController(ctx, router)
APIController(ctx, router)      // NEW: /api/v1/...
WebUIController(ctx, router)    // NEW: static assets + SPA index fallback (replaces the 404 catch-all)
```

`gorilla/mux` matches in registration order, so repo Git routes always win over the SPA fallback.

### JSON API — implemented in `pkg/web/api.go` (read-only, over `pkg/backend`)

> The shipped endpoints use **query params** for `ref`/`path`/`sha` so they can contain slashes,
> rather than the path-style sketch below. Live shape: `GET /api/v1/repos`,
> `/repos/{repo}` (+ `defaultBranch`), `/repos/{repo}/refs`, `/tree?ref=&path=`, `/blob?ref=&path=`,
> `/log?ref=&page=&per_page=`, `/commit?sha=`, `/readme?ref=`, and — via `pkg/gitbug` reading
> git-bug data from `refs/bugs/*` — `/issues?state=open|closed|all` and `/issues/{id}` (full or
> prefix id). Releases: `/releases` (from tags, each with an `assets` list),
> `/releases/{tag}/assets/{name}` (`GET` streamed download; `PUT` upload with **write** token,
> capped by `releases.max_asset_size`, stored under `$DATA_PATH/releases/`), `/archive?ref=&format=`,
> `/raw?ref=&path=`. Statuses: `/statuses?sha=` (read), `POST /statuses/{sha}` (write token),
> `/statuses/{sha}/log` (the CI run's log, fetched from the runner; `?format=steps` for jobs and
> steps as JSON). `/statuses/{sha}/artifacts[/{name}]` (the run's uploads, relayed). Checks: `/checks?page=` (a repository's statuses across commits, newest first).
> Compare: `/compare?from=&to=` (commits between + three-dot diff, `/commit`-shaped).
> Forge pipeline provenance — via `pkg/pipeline` reading `refs/notes/pipeline/*` and
> `refs/pipeline/*`: `/commit?sha=` gains `gate` (verdict note on an epic tip) and `provenance`
> (leaf note on a machine-written commit); `/log` marks each commit `machineWritten`;
> `/pipeline/epics` and `/pipeline/epics/{slug}` render the decision-chain timeline. Payloads are
> versioned JSON and untrusted — an unknown schema degrades to a raw-JSON view, never a broken page.
> All reads anonymous: private and hidden repos are filtered from the list and 404
> for unauthenticated callers.

| Method & path                                   | Returns                                            |
| ----------------------------------------------- | -------------------------------------------------- |
| `GET /api/v1/repos`                             | repos visible to the caller (public + authorized)  |
| `GET /api/v1/repos/{repo}`                      | description, default branch, counts, latest commit |
| `GET /api/v1/repos/{repo}/readme`              | rendered/raw README                                |
| `GET /api/v1/repos/{repo}/tree/{ref}/{path}`   | directory listing at a ref                         |
| `GET /api/v1/repos/{repo}/blob/{ref}/{path}`   | file contents (+ size/mode/binary flag)            |
| `GET /api/v1/repos/{repo}/commits/{ref}`       | paginated commit log                               |
| `GET /api/v1/repos/{repo}/commit/{sha}`        | commit metadata + diff                             |
| `GET /api/v1/repos/{repo}/branches` · `/tags`  | refs                                               |

**Auth:** anonymous reads for public repos (honoring the instance's anon-access setting); a Bearer
**access token** (Soft Serve's existing personal tokens, see `pkg/web/auth.go`) unlocks private
repos and, later, write actions. No new auth system.

### Web UI surface (v1)

- Repo list (search/filter, last-updated, visibility badge).
- Repo view: README, file browser with syntax highlighting, commit log, branches/tags, clone-URL
  copy (SSH / HTTP).
- Commit view with a real diff.
- Jujutsu change IDs: a commit made with [jj](https://github.com/jj-vcs/jj) carries the ID of
  its change in a `change-id` header, and the commit log and commit view show it next to the
  commit ID (`changeId` in the log and commit API). It needs nothing installed on the server.
- Later: blame, content search, and (optional) write actions.

---

## Sprinkle #1 — SSH/TUI enhancements

Built on the existing `pkg/ui` (Bubble Tea v2): `pages/selection` + `pages/repo`, with
`components/{code,viewport,tabs,selector,statusbar,footer,header}`.

| Idea                       | Sketch                                                                   | Size |
| -------------------------- | ------------------------------------------------------------------------ | ---- |
| **Diff viewer**            | Show real diffs in the log tab (chroma-highlighted, side-by-side/inline) | M    |
| ✅ **Fuzzy file finder**   | `Ctrl-P` to jump to any file in the repo                                  | S    |
| ✅ **In-repo content search** | `/`-style grep across tracked files, jump to hits                     | M    |
| **Blame view**             | Per-line author/commit in the code viewer                                | M    |
| ✅ **Clone-URL quick-copy** | Keybind to yank SSH/HTTP clone URLs to the clipboard (OSC52)            | S    |
| ✅ **Repo stats panel**    | Language breakdown + commit-activity sparkline                            | M    |
| ✅ **Activity feed**       | Recent pushes across repos on the selection page                         | M    |
| **Starred / pinned repos** | Pin favorites to the top of the selection list                           | S    |

Start with the **diff viewer** and **fuzzy finder** — highest value, lowest blast radius.

---

## Build & dev workflow

**Production (single binary):**

```bash
make build                    # pnpm install + build, then go build -> ./soft

# …or by hand:
pnpm --dir web install
pnpm --dir web build          # emits pkg/webui/dist/
go build -o soft ./cmd/soft   # one binary, UI baked in
```

**Dev (hot reload):**

```bash
# terminal 1 — Go backend (SSH :23231, HTTP :23232, ...)
go run ./cmd/soft serve

# terminal 2 — Vite dev server on :5173, proxies /api -> http://localhost:23232
pnpm --dir web dev
```

A `Makefile` will wrap these: `make web` (pnpm build), `make build` (web + go), `make dev`.

**Build always works:** `//go:embed all:dist` needs `dist/` to exist, so `pkg/webui/dist/.gitkeep`
is committed (built assets are git-ignored). Until the UI is built the handler serves a small
built-in placeholder, so `go build ./cmd/soft` succeeds on a fresh clone with no Node toolchain.
For releases, run `make web` (or add a `.goreleaser.yml` pre-build hook) before compiling.

---

## Roadmap

- [x] **Phase 0** — Fork established, remotes wired (`origin` → code-public, `upstream` → Charm), this sketch.
- [x] **Phase 1** — `web/` (Vite/React 19/TS/Tailwind 4) builds into `pkg/webui/dist`, embedded via `//go:embed` and served by `WebUIController` at `:23232`; git traffic falls through untouched (`webui.IsUIRequest`).
- [x] **Phase 2** — Read-only JSON API (`pkg/web/api.go`) over `pkg/backend`; React repo browser (list → repo → files/blobs → commits → diffs) with TanStack Query + Zod. Anonymous read only.
- [x] **Phase 3** — Web auth via Soft Serve access tokens (`Authorization: token …` → `UserByAccessToken`); private repos appear when signed in. Also shipped: nested-folder navigation, global search, vim keyboard nav, favorites, and syntax highlighting.
- [x] **Phase 4** — TUI sprinkles: a **fuzzy file finder** (`ctrl+p`, `git ls-tree -r` + `sahilm/fuzzy`) and **in-repo content search** (`/`, live `git grep -I -i -F`) — both modal pickers over the repo that open the hit in the file viewer; content search scrolls to the matching line. Plus a **Stats tab**: language breakdown (`git ls-tree -r -l` + chroma lexers) and a 12-week commit-activity sparkline with author/commit counts (`git/stats.go`); and an **Activity** tab on the repo-list page showing each repo's latest commit, newest first; plus `y`/`Y` keybinds to copy a repo's SSH/HTTP clone command to the clipboard (OSC52). (Diff viewer, file/diff syntax highlighting, and blame already exist upstream.)
- [ ] **Phase 5** *(optional)* — Web write actions (create repo, edit description, settings).
- [x] **Phase 6** — Forge parity, round one (full plan: [forge-parity.md](forge-parity.md)):
  **git-bug issues** read-only in web + TUI (`pkg/gitbug`, Issues tab, thread view, open-count
  badge); **releases from annotated tags** (Releases tab + `tar.gz`/`zip` archive and raw-file
  endpoints); **commit statuses** (first DB migration, GitHub-shaped write API, ✓/✗/● glyphs in
  web log/commit views and TUI log/activity); **CI via act** — the validated zero-code hook
  recipe ([ci.md](ci.md), `scripts/run-act.sh`) and the **`sprinkle-runner` sidecar daemon**
  (`cmd/sprinkle-runner`: queue, HMAC webhook + hook trigger, run log pages, automatic status
  reporting).
- [x] **Phase 7** — Releases v2: uploadable release assets (`PUT/GET
  …/releases/{tag}/assets/{name}`, `releases.max_asset_size` config, Assets section on the
  Releases tab) and the verified goreleaser custom-publisher recipe
  ([forge-parity.md](forge-parity.md) § Publishing from goreleaser).
- [x] **Phase 8** — Compare view: `GET /api/v1/repos/{repo}/compare?from=&to=` (commits between
  + merge-base three-dot diff in the `/commit` shape, truncation flags) and a Compare tab in the
  web UI (ref pickers with swap, commit list, shared diff viewer, shareable URLs).
- [x] **Phase 9** — PR-shaped things without PR machinery: **branch protection**
  (`scripts/pre-receive-require-ci.sh` — pushes to protected refs require green CI via the
  statuses API) and **git-appraise code reviews rendered read-only** (`pkg/gitappraise`,
  `/reviews` API, thread on the commit page + banner on the compare view). Merging stays
  `git merge && git push` by design. See [forge-parity.md](forge-parity.md) § PR-shaped things.
- [x] **Phase 10** — merge-command affordance on the compare view: copyable
  `git fetch && git checkout && git merge --no-ff && git push` when both sides are named
  branches — the terminal-native stand-in for a merge button. **forge-parity.md is fully executed.**
- [x] **Phase 11** — more data already in git, rendered: **verified signature badges** (SSH-signed
  commits/tags checked against registered user keys — "signed by <username>" with no new key
  management), a **Wiki tab** (markdown pages on a `wiki` branch, Gollum-style), and **CI notes
  mirroring** (final commit statuses appended to `refs/notes/devtools/ci`, git-appraise's format,
  so CI verdicts travel with clones; `statuses.mirror_ci_notes` to disable).
- [x] **Phase 12** — instance chrome: a **dark mode toggle** (the same ice-cream palette re-mixed
  as chocolate via CSS-variable overrides on `[data-theme=dark]`; persisted, defaults to the OS
  preference, syntax highlighting switches themes with it) and a **per-instance name chip** in the
  header (`GET /api/v1/meta` serves the config's `name:`; set it per server to tell a public forge
  from an internal one at a glance — it lands in the tab title too).
- [x] **Phase 13** — **lite skinning**: one binary, many looks. A `skin:` block in `config.yaml`
  (or `SOFT_SERVE_SKIN_*`) sets a wordmark, a logo/favicon from the data dir, and five accent
  colors per color mode; see [Skinning](#skinning) below.
- [x] **Phase 14** — **white-label lite**: one instance, several hostnames. A `tenants:` list maps
  a host to a repo-name prefix and a skin; that host wears the skin and sees only its prefix. URLs
  keep the prefix. A tenant can also show a landing page kept as a Markdown file in one of its
  repos. See [Tenants](#tenants-white-label-lite) below.

---

## Skinning

Every instance can wear its own look without a rebuild. Add a `skin:` block to the instance's
`config.yaml` (every key optional; leave the block out for the stock dessert palette):

```yaml
skin:
  title: "Middlefork Code"      # wordmark in the header + browser tab
  logo: "skin/logo.svg"         # relative to the data dir; must stay inside it
  favicon: "skin/favicon.png"   # optional, falls back to the logo
  light:
    accent: "#e0457b"           # links, active tab, name chip   (raspberry)
    surface: "#fff8ee"          # page background                (cream)
    surface_alt: "#fdeccf"      # panels, hover fills            (vanilla)
    ok: "#88c057"               # success / additions            (pistachio)
    info: "#4f9ddb"             # branches, info badges          (blueberry)
  dark:
    accent: "#f0679b"
    surface: "#171210"
    surface_alt: "#271d12"
    ok: "#9ed36e"
    info: "#6fb3e8"
  theme: "dark"                 # first-visit color mode; the visitor's toggle still wins
  font: "'JetBrains Mono', ui-monospace, monospace"   # CSS font-family for the whole UI
  font_url: "https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;700&display=swap"
```

`theme` only decides what a visitor with no stored choice sees first (default: their OS
preference). `font` replaces the `--font-sans` stack; family names, commas and quotes only, so it
can be inlined safely. `font_url` is an absolute http(s) stylesheet (typically Google Fonts) linked
into `<head>` before first paint so the family in `font` actually loads; without it visitors get
whatever of the stack they have installed. All three work per tenant, too.

The same keys work as environment variables (`SOFT_SERVE_SKIN_TITLE`, `SOFT_SERVE_SKIN_LOGO`,
`SOFT_SERVE_SKIN_LIGHT_ACCENT`, `SOFT_SERVE_SKIN_DARK_SURFACE_ALT`, …), so a systemd
`EnvironmentFile` or a container `-e` flag is enough.

### Analytics and other scripts

Soft Serve with Sprinkles ships with no trackers, and none are loaded unless you list them. If you
want to count visits with your own analytics (Plausible, Umami, GoatCounter), add the script to
the skin of the instance or of a tenant:

```yaml
skin:
  scripts:
    - src: "https://plausible.example.com/js/script.js"
      attrs: { data-domain: "code.example.com" }
```

Each entry becomes `<script defer src="…" data-…="…">` at the end of `<head>` on that skin's
pages. `src` is an absolute http(s) URL; `attrs` takes `data-*` attributes only, so the config can
name a script and pass it settings but can't put markup or inline code in the page. At most four
per skin. A tenant gets only its own scripts, never the instance's. YAML only; there is no
environment form.

Two things to know before you turn it on. The script runs on every page of that host, signed-in
pages and private repositories included, so it sees those URLs. And the web UI is a single-page
app, so pick a script that counts history navigations itself (Plausible's standard one does).

How it fits together:

- **Config** (`pkg/config`): colors must be `#rgb`/`#rrggbb` and image paths must resolve inside
  the data dir with an `svg`/`png`/`webp`/`ico`/`jpg` extension. Anything else refuses to start,
  naming the key (`skin.dark.accent: invalid color "red"`).
- **Server** (`pkg/web/skin.go`): the logo and favicon are served at the fixed paths `/skin/logo`
  and `/skin/favicon`, registered ahead of the git routes so a repo named `skin` can't shadow
  them. The URL never chooses the file; the validated config does. `GET /api/v1/meta` gains a
  `skin` object: title, those URLs, and the palette keyed by the CSS variable each color feeds.
- **Page** (`pkg/webui`): the same object is inlined into `index.html` as `window.__SKIN__`
  (replacing the `<!--skin-->` marker), so the pre-paint script applies the palette before the
  first frame — no flash of raspberry on a blue instance. `src/lib/skin.ts` re-applies it when the
  mode toggles, and `Layout.tsx` swaps the wordmark and logo. Everything else keeps using
  `bg-cream` / `text-raspberry`; only what those resolve to changes.
- **Deploy** (`scripts/deploy.sh`): drop files in `scripts/skins/<host>/` and they land in that
  instance's `/var/lib/soft-serve/skin/` on the next deploy.

Out of scope on purpose: syntax-highlighting themes, fonts, user-selectable themes, per-repo
branding, and the SSH TUI (which keeps the stock look).

### Tenants (white-label lite)

Several projects can share one instance and still each get "their" forge: a `tenants:` list in
`config.yaml` (YAML only; there is no environment form for a list) binds hostnames to a
repository-name prefix and a skin:

```yaml
tenants:
  - hosts: ["code.example.com"]   # Host header, case-insensitive, port ignored
    prefix: "example/"            # this host sees repos named example/*
    skin:                         # same keys and rules as the top-level skin:
      title: "Example Code"
      logo: "skin/example/logo.svg"
      light: { accent: "#2563eb" }
      dark: { accent: "#60a5fa" }
```

What a request on `code.example.com` gets:

- **Its skin**, inlined into `index.html` before first paint and returned by `GET /api/v1/meta`,
  whose `skin` is the tenant's and which gains `tenant: {host, prefix}`. `/skin/logo` and
  `/skin/favicon` serve the tenant's files. A tenant without a `skin:` block gets the stock look,
  not the instance's skin.
- **Only its repositories.** `GET /api/v1/repos` is filtered to the prefix, and every repo-scoped
  path — the JSON API, git smart HTTP (clone/push), LFS, `?go-get=1` — answers **404** for a repo
  outside it, public or not. `other/bar` simply does not exist on that host.
- **The same URLs.** This is the lite version: names and links keep the prefix
  (`code.example.com/r/example/foo`, clone `https://code.example.com/example/foo.git`). The web
  home page roots its folder view at the prefix so there is no lonely `example/` folder to click
  through. Prefix-less URLs and per-tenant `http.public_url` (LFS hrefs, JWT
  issuer) are a possible follow-up, not part of this.
- **Go modules under its own name.** `?go-get=1` on a tenant host answers with that host as the
  import root, and also without the prefix: `code.example.com/foo` resolves to the repository
  `example/foo`, so a module can be named after the tenant's domain. See
  [tenant-site.md](tenant-site.md#go-modules-under-the-tenants-name).
- **A landing page, optionally.** For a project site that is "a pitch plus links to the repos"
  rather than a full website, point the tenant at a Markdown file in one of its own repositories:

  ```yaml
      landing:
        repo: "example/site"   # must be inside the prefix; a public repo, normally
        path: "README.md"      # default: the repo's README, found like the repo page does
        ref: "main"            # default: HEAD
        hide_repos: false      # true: the landing links its repos itself, no list below
  ```

  The home page on that host renders the file (same renderer as READMEs: GitHub-flavored
  Markdown, raw HTML escaped, `/r/example/foo` links stay in the app) above the repository list,
  or instead of it with `hide_repos: true`. Editing the page is a push to that repo; nothing on
  the server changes. `GET /api/v1/landing` returns `{repo, ref, path, content}` on the tenant
  host and **404** everywhere else, or whenever the file cannot be read as the visitor (repo not
  created yet, private repo and anonymous visitor, missing ref or file); the SPA then shows the
  plain tenant home. `/api/v1/meta`'s tenant object carries `landing: {hide_repos}` when one is
  configured.

The operator's checklist for standing one up (landing repo, skin files, config block, front door,
DNS, verification, rollback) is [tenant-site.md](tenant-site.md).

What it does **not** change — a tenant is a presentation boundary, not a security boundary:

- Users, SSH keys, admins, collaborators and access tokens are instance-wide. Anyone may open any
  tenant host and sees whatever their access level allows under that prefix. Private repos stay
  private by the usual ACL, not by tenancy.
- SSH and `git://` have no Host header, so they are never tenant-scoped; `ssh://<box>:23231/example/foo`
  works from any name that resolves to the instance. Create a tenant's repos with
  `ssh ... repo create example/foo` as usual.
- The SSH TUI lists every repo.

Operating it: each hostname needs DNS, TLS and routing to the same instance (hub Caddy site block
on the mesh, Cloudflare tunnel ingress for public names), the proxy must pass the original `Host`
through (Caddy and cloudflared do by default), and `http.cors.allowed_origins` must list the
tenant origins if browsers on them call the API cross-origin (same-origin use needs nothing).
Deploying a tenant's logo is the same as a skin: drop it in `scripts/skins/<host>/` and point the
tenant's `skin.logo` at it. Covered by `testscript/testdata/tenants.txtar` end to end.

---

## Open questions

- **Web auth model:** Soft Serve's built-in access tokens for v1 — but this could later sit behind
  the homelab Zitadel SSO (OIDC via the shared `oauth2-proxy`) for a nicer login than pasting tokens.
- **Enabled by default?** Serve the UI on the existing `:23232` always, or behind a
  `web.ui.enabled` config flag (and maybe a dedicated listen addr)?
- **Divergence budget:** how far to drift from upstream before merges hurt — keep ruthlessly to new
  packages + the single `NewRouter` edit.
