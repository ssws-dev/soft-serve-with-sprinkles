# 🍦 Soft Serve with Sprinkles

A self-hostable Git server in one binary: SSH and a TUI for the terminal, and
a web UI with the forge features you actually reach for.

This is the maintained continuation of [Charm's Soft Serve][upstream]. Upstream
was archived in October 2026 with the note that no further security updates
would be applied. This fork carries everything up to its last release
(v0.12.4), keeps fixing what turns up, and adds the sprinkles below.

- **See it running:** <https://ssws.dev>, served by an instance that hosts
  [its own source](https://ssws.dev/r/ssws/soft).
- **Source of truth:** that instance. The [GitHub repository][github] is a
  mirror, there so the project can be found from upstream's fork network.


| In the browser | In the terminal |
|---|---|
| ![The CI tab of a repository, with a run's log open and grouped into jobs and steps](docs/img/web-ci.png) | ![The terminal UI over SSH, listing repositories with their clone commands](docs/img/tui-home.png) |
| ![The commit list of a repository, each commit with its CI result](docs/img/web-commits.png) | ![The commit list in the terminal UI, with a check mark on the commit CI passed](docs/img/tui-commits.png) |

[upstream]: https://github.com/charmbracelet/soft-serve
[github]: https://github.com/ssws-dev/soft-serve-with-sprinkles

## What you get

Everything Soft Serve already did:

- A TUI over SSH to browse repos, files and commits
- Clone and push over SSH, HTTP or the Git protocol; Git LFS over HTTP and SSH
- Repos created on demand with SSH or `git push`; mirrors; nested repo names
- Access control with SSH keys, access tokens, collaborators, public and
  private repos, and an anonymous-access level
- Server-side hooks and webhooks

And the sprinkles:

| | |
|---|---|
| **Web UI** | Repo list with folders and search, file browser with syntax highlighting, commit log and diffs, branches and tags, compare view, dark mode, vim-style keys. Embedded in the binary; sign in with an access token to see private repos. |
| **JSON API** | `/api/v1`, read-only apart from commit statuses and release uploads. The web UI is its first client. |
| **CI** | `sprinkle-runner` runs a repo's ordinary `.github/workflows/*.yml` under [act](https://github.com/nektos/act) on every push and reports a commit status, shown as ✓ / ✗ in the web UI and the TUI. A pre-receive hook can require green CI before a push to a protected branch. See [ci.md](ci.md). |
| **Releases** | Annotated tags become releases with source archives; binaries can be uploaded to them, for example from goreleaser. |
| **Issues and reviews** | [git-bug](https://github.com/git-bug/git-bug) issues and [git-appraise](https://github.com/google/git-appraise) reviews, stored in git and rendered read-only. No tracker database. |
| **More from git** | Verified badges for SSH-signed commits, a wiki from a `wiki` branch, CI verdicts mirrored into git notes. |
| **TUI extras** | Fuzzy file finder (`ctrl+p`), content search (`/`), a stats tab, an activity feed, clone-command copy (`y` / `Y`). |
| **Skins and tenants** | One binary, many looks: a wordmark, logo, colors and font per instance. One instance can also serve several hostnames, each with its own skin, its own slice of the repos and a Markdown landing page. See [tenant-site.md](tenant-site.md). |

What it deliberately is not: there are no pull requests, no merge button and no
issue tracker of its own. Merging is `git merge && git push`. The reasoning is
in [forge-parity.md](forge-parity.md), and the design notes for everything
above are in [SPRINKLES.md](SPRINKLES.md).

## Security

Upstream fixed a long run of advisories in its last months, most of them in
access control. All of those fixes are here. Since the archive, this fork has
fixed two more issues of its own (a tenant-prefix bypass and release assets
outliving a deleted repository) and added tests that state the access rules as
properties: a repository you may not read must be indistinguishable from one
that does not exist, on every route.

If you run upstream Soft Serve at any version, nothing newer than v0.12.4 will
ever fix it. Found a problem here? Please report it privately first, through
[GitHub's advisory form](https://github.com/ssws-dev/soft-serve-with-sprinkles/security/advisories/new).
## Quick start

Download a binary from the [releases](https://ssws.dev/r/ssws/soft?tab=releases)
(Linux, macOS, FreeBSD and Windows, web UI built in), or build one with
`make build`. You need `git` on the machine. Then:

```sh
SOFT_SERVE_INITIAL_ADMIN_KEYS="$(cat ~/.ssh/id_ed25519.pub)" soft serve
```

That creates a `data` directory and starts the server with you as admin:

```sh
ssh -p 23231 localhost                       # the TUI
ssh -p 23231 localhost repo create hello     # or just push to a new name
git clone ssh://localhost:23231/hello
open http://localhost:23232                  # the web UI
```

The other ways to install, and what to set for a real server, are in
[docs/install.md](docs/install.md).

## Documentation

| | |
|---|---|
| [Installation](docs/install.md) | Binaries, building from source, `go install`, first run, coming from upstream |
| [Configuration](docs/configuration.md) | `config.yaml`, environment variables, SQLite or Postgres, Git LFS |
| [Users and access](docs/access.md) | SSH keys, access tokens, anonymous access, collaborators, user management |
| [Repositories](docs/repositories.md) | Creating, nesting, mirroring, renaming, metadata, commit statuses, webhooks |
| [The TUI](docs/tui.md) | Browsing over SSH and locally |
| [Hooks](docs/hooks.md) | Server-side git hooks |
| [Jujutsu (jj)](docs/jj.md) | Change IDs in the web UI; the experimental jj-server companion, `sprinkle-jj` |
| [CI/CD](ci.md) | `sprinkle-runner`, commit statuses, branch protection, reading logs, log sources |
| [Skins and tenants](tenant-site.md) | A look per instance or per hostname, landing pages |
| [Docker](docker.md) and [systemd](systemd.md) | Running it as a container or a service |
| [Design notes](SPRINKLES.md) | How the sprinkles are built, phase by phase |
| [What it is not](forge-parity.md) | Why there are no pull requests or merge button |

## Contributing

Bug reports and patches are welcome. Work happens on the instance behind
<https://ssws.dev>; issues and pull requests opened on the
[GitHub mirror][github] are read too, and patches from there are applied by
hand.

Before sending a change:

```bash
make test         # Go tests, plus the web UI's type-check and unit tests
```

The same checks run in CI from `.github/workflows/sprinkles-ci.yml`, on GitHub
and on the project's own runner.

## Thanks

To [Charm](https://charm.sh) for Soft Serve, and for leaving it open for a
fork to carry on. Most of the code here is theirs.

## License

[MIT](LICENSE), as upstream.
