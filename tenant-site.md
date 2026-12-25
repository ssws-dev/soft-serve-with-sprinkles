# Standing up a tenant site

How to give a project its own hostname on an existing Soft Serve with Sprinkles
instance: its own look, only its repositories, and a landing page kept as a
Markdown file in one of those repositories. The feature itself is described in
[SPRINKLES.md → Tenants (white-label lite)](SPRINKLES.md#tenants-white-label-lite);
this is the operator's checklist.

The examples use a project called **acme** on an instance at `git.example.com`
(SSH on 23231, HTTP on 23232, data in `/var/lib/soft-serve`, run by systemd as
`soft-serve`), being given the hostname `acme.example`. Substitute your own.

A tenant is a *presentation* boundary. Users, keys, admins and the SSH TUI stay
instance-wide; the hostname only decides the skin, the repository prefix and
the landing page. What the tenant host does guarantee is that repositories
outside its prefix do not exist there, for any caller, over the web UI, the
JSON API, git over HTTP, LFS and go-get.

## What you need before you start

| Item | Why |
|---|---|
| A **prefix** (`acme/`) that holds, or will hold, the project's repos on the instance | The host sees only `acme/*` |
| A **landing repo** inside the prefix that is **public** | The landing page is read as the visitor; a private landing repo means no landing page for anonymous visitors |
| A **logo** (SVG or PNG) and accent colors for light and dark mode | The skin; see [SPRINKLES.md → Skinning](SPRINKLES.md#skinning) for the keys |
| A reverse proxy or tunnel in front of the instance that **passes the `Host` header through** | The `Host` header is what selects the tenant |
| Control of the domain's DNS | To point the hostname at that front door |

## Step 1: the landing repo

Create a small public repo inside the prefix whose README *is* the landing
page. Keep it separate from any repo whose contents should stay private: the
whole repo is browseable on the tenant host.

```sh
# With a key that is admin on the instance. Quote the whole remote command:
# ssh re-splits a multi-word description otherwise ("accepts 1 arg(s),
# received 3"). Repos are public unless created with -p.
ssh -p 23231 git.example.com "repo create acme/site -d 'acme.example landing page'"
ssh -p 23231 git.example.com repo info acme/site | grep Private      # Private: false

git clone ssh://git.example.com:23231/acme/site && cd site
$EDITOR README.md                                               # the landing page
git add README.md && git commit -m 'landing page' && git push origin HEAD
```

The README is GitHub-flavored Markdown rendered with the same component the
repo pages use: raw HTML is escaped, images work, and links of the form
`/r/acme/widget` stay inside the app. Links to repos that are still private
404 for visitors, so leave those unlinked until they ship.

## Step 2: the skin files

Logo and favicon are files inside the instance's data directory. Give each
tenant a subdirectory so instance and tenant files do not collide:

```sh
sudo install -d -o soft-serve -g soft-serve /var/lib/soft-serve/skin/acme
sudo install -o soft-serve -g soft-serve -m 0644 logo.svg /var/lib/soft-serve/skin/acme/logo.svg
```

If you deploy with `scripts/deploy.sh`, put the file under
`scripts/skins/<deploy-host>/acme/` instead and the next deploy ships it; see
[scripts/skins/README.md](scripts/skins/README.md).

## Step 3: the tenant block in `config.yaml`

Back the config up, add the block, restart, and check the server accepted it.
A bad block is fatal at start, with the offending key in the message.

```sh
sudo cp -n /var/lib/soft-serve/config.yaml /var/lib/soft-serve/config.yaml.pre-tenants
sudo tee -a /var/lib/soft-serve/config.yaml <<'YAML'

tenants:
  - hosts: ["acme.example", "www.acme.example"]
    prefix: "acme/"
    skin:
      title: "acme"
      logo: "skin/acme/logo.svg"
      light: { accent: "#0f9d6e", surface: "#f6faf8", surface_alt: "#e2f3ec", info: "#0891b2" }
      dark:  { accent: "#00ff88", surface: "#0a0a0a", surface_alt: "#161616", info: "#00d4ff" }
      theme: "dark"           # optional: what a first-time visitor sees
      font: "'JetBrains Mono', ui-monospace, monospace"       # optional
      font_url: "https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;700&display=swap"
    landing:
      repo: "acme/site"
      hide_repos: true        # flip to false when the first repo goes public
YAML
sudo systemctl restart soft-serve
sudo journalctl -u soft-serve -n 5 --no-pager     # no FATAL line
```

If the instance already has a `tenants:` list, add an entry to it instead of
appending a second list (YAML keeps the last one, silently).

## Step 4: check it on the server, before any DNS change

The tenant is selected by the `Host` header, so everything can be verified
against `localhost` first:

```sh
H="Host: acme.example"
curl -s -H "$H" localhost:23232/api/v1/meta                   # skin.title + tenant{prefix, landing}
curl -s -H "$H" localhost:23232/api/v1/landing | head -c 300  # the README
curl -s -H "$H" localhost:23232/api/v1/repos                  # only acme/* (the public ones)
curl -s -o /dev/null -w "%{http_code}\n" -H "$H" localhost:23232/api/v1/repos/other/repo  # 404
curl -s -o /dev/null -w "%{http_code}\n" -H "$H" localhost:23232/skin/logo                # 200
curl -s localhost:23232/api/v1/meta | grep -c tenant          # 0: the bare host is unchanged
```

## Step 5: put the hostname in front of the instance

Whatever already fronts the instance needs to accept the new hostname and
forward it to the same HTTP port with the `Host` header intact.

**Caddy** (keeps the header by default):

```
acme.example, www.acme.example {
    reverse_proxy localhost:23232
}
```

**nginx** needs it said: `proxy_set_header Host $host;` in the `location`
that proxies to `http://localhost:23232`.

**Cloudflare Tunnel** passes the header through. Add a public hostname per
name to the tunnel that already serves the instance, with the same origin
(`http://localhost:23232`). With remote-managed ingress the API replaces the
whole list on `PUT`, so read the current rules first and send them back with
the new hostnames added.

## Step 6: DNS

Point the hostname (and `www`, if used) at the front door. If the name
currently belongs to something else, such as a static site host, detach it
there first and keep the old target somewhere you can point back to.

## Step 7: verify from outside

```sh
curl -sI https://acme.example | head -1                      # HTTP/2 200
curl -s https://acme.example/api/v1/meta | jq .tenant        # {host, prefix, landing}
curl -s https://acme.example/api/v1/landing | jq -r .path    # README.md
curl -s https://acme.example/ | grep -c __SKIN__             # 1: skin inlined before first paint
```

Open it in a browser in light and dark mode. From now on, editing the landing
page is a push to the landing repo; nothing on the server changes.

## Go modules under the tenant's name

A tenant host answers Go's `?go-get=1` lookup under its own hostname, and
without the prefix. With the block above, a module whose `go.mod` says
`module acme.example/widget` and that lives in the repository `acme/widget`
installs with:

```sh
go install acme.example/widget/cmd/widget@latest
```

The answer points Go at `https://acme.example/acme/widget.git`, so the tenant
host must be reachable over HTTPS on the default port and the repository must
be public. The full name (`acme.example/acme/widget`) is answered too, and
wins if both spellings name a repository.

## Rollback

Each step undoes independently: DNS back to the previous target; remove the
hostnames from the proxy or tunnel; restore `config.yaml.pre-tenants` and
restart. The landing repo and skin files can stay; they do nothing without a
tenant block.

## Known limits (lite tenancy)

- **URLs keep the prefix.** `acme.example/r/acme/widget`, clone
  `https://acme.example/acme/widget.git`.
- **`http.public_url` is per instance.** LFS hrefs and the clone URL printed
  by `repo create` still name the instance's own host. HTTPS clone through
  the tenant host works because the web UI builds clone URLs from the page
  origin.
- **The SSH hint uses the page hostname.** The repo page prints
  `ssh://acme.example:23231/...`, which is only right if SSH is reachable on
  that name.
- **Private repos are invisible, not forbidden.** Anonymous visitors see an
  empty list; signed-in collaborators see what their access allows. Visibility
  is per repo: `ssh -p 23231 git.example.com repo private acme/<name> false`.
- **SSH is not tenant-aware.** Over SSH and in the TUI every repository the
  user may read is visible, whatever hostname they connected to.
