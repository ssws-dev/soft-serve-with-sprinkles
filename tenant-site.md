# Standing up a tenant site

How to give a project its own hostname on an existing Soft Serve with Sprinkles
instance: its own skin, only its repositories, and a landing page kept as a
Markdown file in one of those repositories. The feature itself is described in
[SPRINKLES.md → Tenants (white-label lite)](SPRINKLES.md#tenants-white-label-lite);
this is the operator's checklist, with **natorinator.com** worked through at the
end as the first real cutover.

A tenant is a *presentation* boundary. Users, keys, admin and the SSH TUI stay
instance-wide; the hostname only decides the skin, the repository prefix, and the
landing page. Pick the instance accordingly: a site on the public internet goes
on **code-public** (`code.middlefork.org`, Cloudflare tunnel), a mesh-only site on
**code-mesh** (`code.bcc.sh`, hub Caddy). See
`~/code/erewhon/homeops/CODE-FORGE-FOR-AGENTS.md` for which key is admin where.

## What you need before you start

| Item | Why |
|---|---|
| A **prefix** (`natorinator/`) that already holds, or will hold, the project's repos on that instance | The host sees only `prefix/*`; nothing outside it exists on that host |
| A **landing repo** inside the prefix that is **public** | `GET /api/v1/landing` reads it as the visitor; a private landing repo is "no landing page" for anonymous visitors |
| A **logo** (SVG or PNG) and two accent colors (light and dark) | The skin; see SPRINKLES.md → Skinning for the keys |
| The instance running a build ≥ `3c825cb` (tenants + landing) | `soft --version` on the guest prints the commit; older builds ignore `tenants:` |
| A way to put the hostname in front of the instance | code-public: a public hostname on its Cloudflare tunnel; code-mesh: a hub Caddy site block |
| Control of the domain's DNS | CNAME to the tunnel (public) or the hub (mesh) |

## Step 1 — the landing repo

Create a small public repo inside the prefix whose README *is* the landing page.
Keep it separate from any repo whose contents should stay private: the whole
repo becomes browseable on the tenant host.

```sh
# from a box whose key is admin on the instance (code-public: delphi, euclid).
# Quote the whole remote command: ssh re-splits a multi-word description otherwise
# ("accepts 1 arg(s), received 3"). Repos are public unless created with -p.
ssh -p 23232 code.bcc.sh "repo create natorinator/site -d 'natorinator.com landing page'"
ssh -p 23232 code.bcc.sh repo info natorinator/site | grep Private      # Private: false

git clone ssh://code.bcc.sh:23232/natorinator/site && cd site
$EDITOR README.md                                               # the landing page
git add README.md && git commit -m 'landing page' && git push origin HEAD
```

The README is GitHub-flavored Markdown rendered with the same component the
repo pages use: raw HTML is escaped, images work, and links of the form
`/r/natorinator/protectinator` stay inside the app. Links to repos that are
still private 404 for visitors, so leave those unlinked until they ship.

## Step 2 — the skin files

Skins are shipped by `scripts/deploy.sh` from `scripts/skins/<deploy-host>/`
to `/var/lib/soft-serve/skin/` on the guest. Give each tenant a subdirectory so
instance and tenant files do not collide:

```
scripts/skins/code-public/natorinator/logo.svg
```

Commit the file; the next deploy of that host ships it. Until then (or for a
one-off) copy it by hand:

```sh
incus file push scripts/skins/code-public/natorinator/logo.svg \
  code-public/var/lib/soft-serve/skin/natorinator/logo.svg -p
incus exec code-public -- chown -R --reference=/var/lib/soft-serve /var/lib/soft-serve/skin
```

## Step 3 — the tenant block in `config.yaml`

The config lives on the guest at `/var/lib/soft-serve/config.yaml`, outside git.
Back it up, append the block, restart, and check the server accepted it (a bad
block is fatal at start, with the offending key in the message).

```sh
incus exec code-public -- cp -n /var/lib/soft-serve/config.yaml /var/lib/soft-serve/config.yaml.pre-tenants
incus exec code-public -- tee -a /var/lib/soft-serve/config.yaml <<'EOF'

tenants:
  - hosts: ["natorinator.com", "www.natorinator.com"]
    prefix: "natorinator/"
    skin:
      title: "natorinator"
      logo: "skin/natorinator/logo.svg"
      light: { accent: "#0f9d6e", surface: "#f6faf8", surface_alt: "#e2f3ec", info: "#0891b2" }
      dark:  { accent: "#00ff88", surface: "#0a0a0a", surface_alt: "#161616", info: "#00d4ff" }
      theme: "dark"                                     # first visit opens dark, like the old site
      font: "'JetBrains Mono', ui-monospace, 'Cascadia Code', 'Fira Code', Consolas, monospace"
      font_url: "https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;700&display=swap"
    landing:
      repo: "natorinator/site"
      hide_repos: true        # flip to false when the first repo goes public
EOF
incus exec code-public -- systemctl restart soft-serve
incus exec code-public -- journalctl -u soft-serve -n 5 --no-pager   # no FATA line
```

If the instance already has a `tenants:` list, add an entry to it instead of
appending a second list (YAML keeps the last one, silently).

## Step 4 — check it from inside the guest, before any DNS changes

The tenant is selected by the `Host` header, so everything can be verified
against `localhost` first:

```sh
incus exec code-public -- bash -c '
  H="Host: natorinator.com"
  curl -s -H "$H" localhost:23232/api/v1/meta                 # skin.title + tenant{prefix, landing}
  curl -s -H "$H" localhost:23232/api/v1/landing | head -c 300  # the README
  curl -s -H "$H" localhost:23232/api/v1/repos                # only natorinator/* (public ones)
  curl -s -o /dev/null -w "%{http_code}\n" -H "$H" localhost:23232/api/v1/repos/smithy/tokenator  # 404
  curl -s -o /dev/null -w "%{http_code}\n" -H "$H" localhost:23232/skin/logo                      # 200
  curl -s localhost:23232/api/v1/meta | grep -c tenant       # 0: the bare host is unchanged
'
```

## Step 5 — put the hostname in front of the instance

**code-public (Cloudflare tunnel, remote-managed ingress).** The tunnel's
ingress is a single list that is replaced wholesale by `PUT`, so re-send the
existing rules with the new hostnames added. Origins are `localhost` inside the
guest; the `Host` header is passed through unchanged, which is what selects the
tenant.

```sh
TOK=$(ho secret get cloudflare/provisioning-token)       # needs Cloudflare Tunnel: Edit
ACCT=9167b9cf544ff81832e2114ed944e938
TUN=e45e0b4a-875e-4d8f-b22b-bc513dceb7bf                 # tunnel "code-public"
curl -sS -X PUT -H "Authorization: Bearer $TOK" -H "Content-Type: application/json" \
  --data '{"config":{"ingress":[
    {"hostname":"code.middlefork.org","service":"http://localhost:23232"},
    {"hostname":"natorinator.com","service":"http://localhost:23232"},
    {"hostname":"www.natorinator.com","service":"http://localhost:23232"},
    {"service":"http_status:404"}]}}' \
  "https://api.cloudflare.com/client/v4/accounts/$ACCT/cfd_tunnel/$TUN/configurations"
```

Read the current list first (`GET` on the same URL) so nothing is dropped.

**code-mesh (hub Caddy).** Add a site block in
`config/delphi/hub/Caddyfile` (homeops) that reverse-proxies to the guest and
keeps the Host header (Caddy's default), then redeploy the hub per
`HOMELAB-ACCESS-FOR-AGENTS.md`. The hostname must resolve on the mesh (CoreDNS).

## Step 6 — DNS

Point the apex and `www` at the front door as proxied CNAMEs to
`<tunnel-id>.cfargotunnel.com` (code-public) or the hub (code-mesh). If the
hostname currently belongs to something else, detach it there first (for a
Cloudflare Pages project: remove the custom domain, keeping the `*.pages.dev`
address as the rollback target).

## Step 7 — verify from outside, then watch

```sh
curl -sI https://natorinator.com | head -1                      # HTTP/2 200
curl -s https://natorinator.com/api/v1/meta | jq .tenant        # {host, prefix, landing}
curl -s https://natorinator.com/api/v1/landing | jq -r .path    # README.md
curl -s https://natorinator.com/ | grep -c __SKIN__             # 1: skin inlined before first paint
curl -sI https://www.natorinator.com | head -1
```

Open it in a browser in both light and dark mode. Editing the landing from now
on is a push to the landing repo; nothing on the server changes.

## Rollback

Each step undoes independently: DNS back to the previous target (and re-add
the Pages custom domain if there was one); remove the hostnames from the tunnel
ingress; restore `config.yaml.pre-tenants` and restart. The landing repo and
skin files can stay; they do nothing without a tenant block.

## Known limits (lite tenancy)

- **URLs keep the prefix.** `natorinator.com/r/natorinator/protectinator`, clone
  `https://natorinator.com/natorinator/protectinator.git`. Prefix-less URLs are a
  possible follow-up.
- **`http.public_url` is per instance.** `?go-get=1` import roots, LFS hrefs and
  the clone URL printed by `repo create` still name the instance's own host
  (`code.middlefork.org`). HTTPS clone through the tenant host works because the
  SPA builds clone URLs from the page origin.
- **The SSH hint uses the page hostname.** The repo page prints
  `ssh://natorinator.com:23231/...`; code-public has no public SSH, so that
  hint is wrong on the tenant host exactly as it is on `code.middlefork.org`.
- **Private repos are invisible, not forbidden.** Anonymous visitors see an
  empty list; signed-in collaborators see what their access allows. Visibility is
  per repo: `ssh -p 23232 code.bcc.sh repo private natorinator/<name> false`.

---

## Worked example: natorinator.com

**Today (2026-10-18).** `natorinator.com` and `www` are a Cloudflare Pages
project, `natorinator-com`, in zone `be9a935cd1ae3ebdc8023b7b6807b3a8`
(account `9167b9cf…`), serving a static Vite page: "Home of the world's finest
-inators", three "coming soon" cards (protectinator, desktopinator, gaol) and a
link to github.com/natorinator. Its source is `~/code/natorinator/natorinator.com`
(also the private repo `natorinator/natorinator.com` on code-public). Palette:
`#0a0a0a` background, `#00ff88` / `#00d4ff` accents; favicon a purple bolt
(`#863bff`), now copied to `scripts/skins/code-public/natorinator/logo.svg`.

**The repos.** code-public already has the prefix: `natorinator/desktopinator`,
`explorinator`, `natorinator.com`, `observinator`, `protectinator`, `qinator`,
`scrutinator` — **all private**, and the GitHub org's repos are private too. So
on day one the tenant host shows the landing page and no repositories, which
matches what the site says today ("coming soon"). Each project goes live with
one command when it is ready:

```sh
ssh -p 23232 code.bcc.sh repo private natorinator/protectinator false
```

and then flip `hide_repos` to `false` (or just link it from the README).

**The landing repo.** New public repo `natorinator/site` rather than making
`natorinator/natorinator.com` public: the Pages source does not need to be
browseable, and the new repo is only a README and a logo. Draft README:

```markdown
# natorinator

**Home of the world's finest -inators.** DevSecOps tools that get the job done.

| | | |
|---|---|---|
| 🛡️ **protectinator** | A comprehensive security scanning tool | coming soon |
| 🖥️ **desktopinator** | A Wayland compositor with batteries included | coming soon |
| 🔒 **gaol** | A containerization tool with security features | coming soon |

Code lives here, on this host, as each tool ships; until then the cards above
are promises. Questions: [github.com/natorinator](https://github.com/natorinator).
```

When protectinator goes public, its row becomes
`[**protectinator**](/r/natorinator/protectinator)`.

**Prerequisite.** code-public runs `80490de` (pre-tenants). Deploy first:

```sh
scripts/deploy.sh --incus code-public       # from a cluster member; ships the skin dir too
incus exec code-public -- soft-sprinkles --version
```

**Then** steps 1–4 above exactly as written (the config block above *is* the
natorinator block), and the cutover:

1. Tunnel ingress: the `PUT` in step 5 (adds `natorinator.com` + `www`, keeps
   `code.middlefork.org`). Nothing is visible yet; DNS still points at Pages.
2. Detach the Pages custom domain:
   `DELETE /accounts/$ACCT/pages/projects/natorinator-com/domains/natorinator.com`
   (the project keeps `natorinator-com.pages.dev`, the rollback target).
3. DNS in the natorinator.com zone: `natorinator.com` and `www` → CNAME
   `e45e0b4a-875e-4d8f-b22b-bc513dceb7bf.cfargotunnel.com`, proxied. Neither
   stored Cloudflare token (`deploy-token`, `zero-trust-token`) can read or
   write DNS, so this is the dashboard or a token with *Zone → DNS → Edit* on
   that zone.
4. Step 7 from outside. Downtime is the seconds between 2 and 3.

**Rollback.** Re-add `natorinator.com` as a Pages custom domain and point the
CNAMEs back at `natorinator-com.pages.dev`; drop the two hostnames from the
tunnel ingress. The tenant block can stay.

**Afterwards.** Archive the Pages project once the tenant has been live for a
while; retire `~/code/natorinator/natorinator.com` or keep it as the record of
the old page. Update `homeops/infra-map/infra.yaml` (`natorinator` entry:
`runtime: cf-pages` → code-public tenant).
