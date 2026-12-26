# Installation

**Download a binary.** Each [release](https://ssws.dev/r/ssws/soft?tab=releases)
has archives for Linux, macOS, FreeBSD and Windows, with the web UI built in,
and a `checksums.txt`. Unpack one and you have `soft`. You also need `git`
on the machine.

**Or build it.** You need `git`, Go, and Node with `pnpm` for the web UI.

```bash
git clone https://ssws.dev/ssws/soft.git
cd soft
make build        # builds the web UI, then one binary: ./soft
./soft --version
```

**Or let Go fetch and build it:**

```bash
go install ssws.dev/soft/cmd/soft@latest
```

That gives you the full server and TUI, but a placeholder page where the web
UI would be: the UI is built with Node and is not checked in. The same goes
for `go build -o soft ./cmd/soft` in a clone without running `make web`.

Charm's packages (`brew install charmbracelet/tap/soft-serve`, their apt and
yum repos) and `go install github.com/charmbracelet/soft-serve/...` install
upstream, not this project.

To run it in a container, see [docker.md](../docker.md). To run it as a service,
see [systemd.md](../systemd.md).

Coming from upstream Soft Serve? The data directory is compatible: stop the
old server, back the directory up, and start this binary against it. Database
migrations run on start.


## Setting up a server

Make sure `git` is installed, then run `soft serve`. That’s it.

This will create a `data` directory that will store all the repos, ssh keys,
and database.

By default, program configuration is stored within the `data` directory. But,
this can be overridden by setting a custom path to a config file with `SOFT_SERVE_CONFIG_LOCATION`
that is pre-created. If a config file pointed to by `SOFT_SERVE_CONFIG_LOCATION`,
the default location within the `data` dir is used for generating a default config.

To change the default data path use `SOFT_SERVE_DATA_PATH` environment variable.

```sh
SOFT_SERVE_DATA_PATH=/var/lib/soft-serve soft serve
```

When you run Soft Serve for the first time, make sure you have the
`SOFT_SERVE_INITIAL_ADMIN_KEYS` environment variable is set to your ssh
authorized key. Any added key to this variable will be treated as admin with
full privileges.

Using this environment variable, Soft Serve will create a new `admin` user that
has full privileges. You can rename and change the user settings later.

If you'd like a repository to exist the moment the server finishes booting,
with no human logging in to run `repo create`, set `SOFT_SERVE_DEFAULT_REPO`
to a repository name. This is useful for GitOps tools like ArgoCD that need a
git remote to point at as part of their own bootstrap (e.g. from a Helm chart
or Terraform apply):

```sh
SOFT_SERVE_INITIAL_ADMIN_KEYS="$(cat ~/.ssh/id_ed25519.pub)" \
SOFT_SERVE_DEFAULT_REPO=gitops \
  soft serve
```

The repository is created empty and public, exactly as if a human had run
`repo create gitops` with no flags; only its *existence* is guaranteed on
boot, not its reachability, which is still governed entirely by the
`anon-access`/`allow-keyless` settings described in [access.md](access.md#authentication). Booting again against
the same data directory is a no-op if the repository already exists.

Check out [systemd.md](../systemd.md) on how to run Soft Serve as a service using
Systemd.


Next: [configuration](configuration.md), then [users and access](access.md).

[Back to the README](../README.md)
