# Jujutsu (jj)

Two separate things, and you can have the first without the second.

## Change IDs, always on

A commit made with [jj](https://github.com/jj-vcs/jj) carries the ID of its
change in a `change-id` header of the Git commit. A change keeps that ID
when it is rewritten, so it names the piece of work, and the commit ID names
one version of it. The commit log and the commit page show the first eight
letters next to the commit ID, and the log and commit API return the whole
ID as `changeId`.

This works for anything pushed from jj, including a plain `jj git push`.
Nothing is installed or configured, and commits made with Git show nothing.

## jj's own protocol, experimental and off by default

[jj-server](https://github.com/jj-vcs/jj-server) is upstream's server for
jj's native storage: commits, the operation log and bookmarks live on the
server, and the client talks gRPC to it. It is young, and its authors say
its storage and protocol change without migrations.

Soft Serve with Sprinkles does not contain it. It can sit in front of a
companion service that does, so that jj and the forge share one address:

```yaml
jj:
  url: "http://127.0.0.1:28081"
```

or `SOFT_SERVE_JJ_URL`. With that set:

- requests under `/jj/v1/` and to the `/jj_server.*` gRPC services are
  passed on to the companion unchanged, `Authorization` header included;
- the HTTP server accepts HTTP/2 without TLS, which gRPC needs when a
  reverse proxy ends TLS in front of it (in Caddy:
  `reverse_proxy h2c://forge:23232`);
- `/api/v1/meta` reports `"jj": true`.

The forge decides nothing about these calls. The companion checks each
caller by asking the forge about the token it was sent. A repository
named `jj/v1/...` or `jj_server.*` would be hidden behind these paths
while the setting is on.

On such a server, a repository that somebody uses through jj gets an **In
progress** tab in the web UI: each person's stacks of changes that are on no
branch yet, newest first, with the change being edited, conflicts, and the
branch each stack starts from. Click a change to open it in place: the rest
of its description, the files it touches and the diff against its parent.
A change made a few seconds ago, or one with a conflict, has no diff to
show.

The companion serves the list (`/jj/v1/repos/<repo>/wip`) and each diff
(`/jj/v1/repos/<repo>/wip/<commit>`) to people who may push to the
repository, and the tab is absent for everyone else and for repositories
nobody uses with jj. The diffs never touch the forge's own Git repository,
so work in progress stays invisible to people who can only read it.

With the setting absent, none of this exists: no routes, no HTTP/2 without
TLS, nothing in the API.

Git stays the source of truth: bookmarks moved in jj arrive as ordinary
branch pushes made with the user's own token, so branch protection, hooks
and CI apply as they do to any push, and people who clone with Git see
ordinary commits.

## The companion, `sprinkle-jj`

The companion is a separate program in this repository,
`cmd/sprinkle-jj`. It is still an experiment: it works, it has tests, and
it depends on a server whose storage format is not settled, so don't put
work in it that exists nowhere else. It does four things:

- **Front door.** It is the only thing that talks to jj-server. Every gRPC
  call names a project or a repository; the companion asks the forge
  whether the caller's token may push to the forge repository behind it,
  and for a repository, whether it is the caller's own. Anything else gets
  "not found".
- **A repository per person.** `POST /jj/v1/repos/<owner>/<repo>` with a
  forge token gives the caller their own jj repository for that forge
  repository, importing its Git history the first time.
- **Sync, both ways.** A bookmark you move becomes a push of that branch to
  the forge, made with your token. A push to the forge by anyone moves the
  bookmark in everyone's jj repository.
- **Work in progress.** The list and diffs behind the In progress tab.

What the sync will and won't do with a bookmark:

| You did | The forge's branch | What happens |
|---|---|---|
| Made a new bookmark | does not exist | Pushed as a new branch |
| Moved it forward | where you last saw it | Pushed (a fast-forward) |
| Rewrote the change under it | where you last saw it | Pushed, replacing the branch, the way `jj git push` does |
| Rewrote the change under it | moved by someone else | Not pushed; the import gives you a conflicted bookmark to sort out |
| Moved it backwards | ahead of you | Not pushed |
| Nothing | deleted on the forge | Stays deleted; your leftover bookmark is not pushed back |
| Deleted the bookmark | exists | The branch stays: deletions are not sent |

A change with a conflict, or a signed commit, is not copied to Git at all.

### Running it

You need three programs: `sprinkle-jj`, and `jj-server` and its `jj` client
built from [jj-vcs/jj-server](https://github.com/jj-vcs/jj-server). The
stock `jj` does not have the `jj server` commands yet.

`sprinkle-jj` for Linux is in each release as
`sprinkle-jj_<version>_linux_<arch>.tar.gz`, next to the systemd units from
`scripts/jj/`. Or build it: `go build ./cmd/sprinkle-jj`. It also needs
`git` on its path.

```sh
jj-server --host 127.0.0.1 --port 28080 --store-type sqlite \
  --sqlite-path /var/lib/sprinkle-jj/server/meta.db \
  --blob-path /var/lib/sprinkle-jj/server/blobs \
  --auth-token-file /etc/sprinkle-jj/upstream.token

sprinkle-jj -listen 127.0.0.1:28081 \
  -upstream http://127.0.0.1:28080 -upstream-token-file /etc/sprinkle-jj/upstream.token \
  -forge http://127.0.0.1:23232 -forge-token-file /etc/sprinkle-jj/forge.token \
  -state /var/lib/sprinkle-jj/state -jj /path/to/jj-with-server \
  -public-url https://forge.example
```

`upstream.token` is any secret the two share; keep jj-server on loopback.
`forge.token` is a forge access token the companion fetches with. It needs
no right to push: nothing is ever pushed with it. Then point the forge at
the companion with `jj.url` as above.

`scripts/jj/` has systemd units for both and an install script for an Incus
guest that already runs the forge.

### Using it

With the `jj` build that has `jj server` on your path as `jjs`, and a forge
token in a file named by `JJ_SERVER_CLIENT_AUTH_TOKEN_FILE`:

```sh
scripts/jj/jj-forge-clone https://forge.example owner/repo
cd repo
# edit, then:
jjs describe -m "what this does"
jjs bookmark create my-feature -r @    # shows up on the forge as a branch
```

You can clone any repository you may push to. There is no push command:
moving a bookmark is the push.

The design notes, and the record of the experiment this grew out of, are
in [design/jj-native-storage.md](design/jj-native-storage.md).
