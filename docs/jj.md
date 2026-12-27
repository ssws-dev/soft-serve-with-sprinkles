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

The companion itself is still an experiment and lives on the
`spike/jj-server` branch, under `spike/jj/`, with its design notes in
`docs/design/jj-native-storage.md` there. Git stays the source of truth:
bookmarks moved in jj arrive as ordinary branch pushes made with the
user's own token, so branch protection, hooks and CI apply as they do to
any push, and people who clone with Git see ordinary commits.
