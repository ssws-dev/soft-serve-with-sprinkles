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

### CI on a change before it is on a branch (an experiment)

With a [`sprinkle-runner`](../ci.md) next to the forge, the In progress tab
gets a **Run CI** button on each open change. It runs the repository's
workflows on that commit, as a push to a branch named `wip/<change ID>`,
and the row shows ✓ or ✗ when it is done. Nothing is pushed anywhere: the
branch exists only in the runner's checkout.

The forge cannot do this by itself, because a change that is on no branch
is not in its repository. So the companion does the three things the forge
does for a pushed commit:

| What | How |
|---|---|
| Start the run | `POST /jj/v1/repos/<repo>/wip/<commit>/ci` calls the runner's `/trigger` with `"source": "jj"` |
| Hand over the commit | The runner fetches `GET …/wip/<commit>/bundle`, a Git bundle of the commit with its history, in place of cloning from the forge |
| Keep the result | The runner posts its statuses to `POST …/wip/<commit>/status`; the work-in-progress list carries the last one for each commit |

All three follow the rule of the tab itself: a forge token that may push to
the repository. The runner uses the token it already posts statuses with,
and reaches the companion through the forge's own address (`-api-url`), so
the runner needs no new settings.

Turn it on with three more flags on `sprinkle-jj`:

```sh
  -runner http://127.0.0.1:8977 \
  -runner-secret-file /etc/sprinkle-jj/runner.secret \
  -grant-secret-file /etc/sprinkle-jj/grant.secret
```

`runner.secret` is the runner's `-trigger-secret`, so the runner has to be
started with one. `grant.secret` is its `-grant-secret`, and is optional:
see below. With the systemd unit from `scripts/jj/`, put the flags in
`/etc/sprinkle-jj/sprinkle-jj.env` as one line, `SPRINKLE_JJ_CI_FLAGS=…`;
the install script keeps that line when it rewrites the file.

**Who sees the run.** A run's log shows unpublished work, so the runner
does not treat it like the repository's other runs. Being able to read the
repository, or the repository being public, does not open it, and the run
list leaves it out. It opens with a grant for the repository's
work-in-progress scope, which only the companion makes, and only on the
links it gives to people who may push. That is what `-grant-secret-file` is
for. Without it the link is bare and the page says "not found", unless the
runner runs with `-runs-public`.

What to know before relying on it:

- A run is of one commit. Rewrite the change and it is a new commit that has
  not been run. The row then shows the earlier version's result, dimmed, and
  says which commit it was; run it again, or let it run by itself (below).
- Workflows that only run on certain branches (`on: push: branches: [main]`)
  do not run, the same as for any other branch called `wip/…`.
- The bundle carries the whole history, so a big repository makes for a
  slow start.
- A runner that dies mid-run leaves "running" behind. After half an hour
  the change can be run again.
- Results are kept for the last 200 commits of a repository.

### A preview of a site, per change (an experiment)

For a repository that builds a website, a run of a change can leave a
preview behind: the built site, served by the runner, with a link on the
change in the In progress tab. The link belongs to the change, not the
commit, so it is still there after an amend or a rebase, marked "of an
earlier version" until the new version has been built.

The workflow builds the site and uploads the output as an artifact named
`preview`:

```yaml
      - run: pnpm exec vite build --base=./
      - uses: actions/upload-artifact@v4
        with:
          name: preview
          path: dist
```

The runner needs `-artifacts`. Nothing else is configured: a run of a
change in progress that uploaded `preview` says so in its report, and the
companion puts **preview ↗** and **Copy link to share** on the change.

**The link is the key.** It looks like
`https://<runner>/preview/<repo>/<run>/<grant>/`. The grant in it opens that
one run's preview and nothing else: not the log, not the other artifacts,
not another run. Anyone who has the link and can reach the runner can open
the preview, with no account, until the grant runs out a day after the list
was last read. So the link in the tab is also the one to send to somebody.
It needs `-grant-secret-file`; without it there is no link.

**What the site has to put up with:**

- It is served below a path, not at the root of a host. Links that start
  with `/` point outside the preview. Build with relative links (Vite:
  `--base=./`; most generators have the same switch).
- Its pages run in an origin of their own (a `sandbox` policy without
  `allow-same-origin`). Scripts, styles, fonts and `fetch` of the site's own
  files work. Cookies, `localStorage` and service workers do not. That is
  the price of rendering what a workflow uploaded next to the run logs: a
  script in a preview cannot read them.
- A page's address includes the grant. An analytics script in the page
  reports that address to wherever it reports. Leave it out of the preview
  build.
- One file can be at most 64 MB. A missing page gets the site's own
  `404.html` if it has one.
- The preview goes when the runner prunes the run (`-keep`, 20 runs a
  repository by default).

**Running by itself.** A preview nobody has to ask for is more useful than
one behind a button, so a repository can have its changes run without being
asked. The checkbox at the top of the In progress tab switches it on for
that repository (`POST /jj/v1/repos/<repo>/wip/auto` with `{"on": true}`),
for anyone who may push. From then on the companion starts a run for the
newest change of each stack once it

- has a description and is not empty or conflicted,
- has been left alone for a minute, and
- was written after the switch was turned on, and has not been run.

Each version is run once. Lower changes of a stack are not run by
themselves; the button still works on them. If the runner cannot be
reached, the companion tries that version again five minutes later.

The design notes, and the record of the experiment this grew out of, are
in [design/jj-native-storage.md](design/jj-native-storage.md).
