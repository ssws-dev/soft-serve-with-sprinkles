# Jujutsu-native storage in Soft Serve with Sprinkles

Status: design and the record of a spike. Written 2026-12-26 against
`jj-vcs/jj` at `323ef1c` (0.48.0) and `jj-vcs/jj-server` at `44ce9be`. Both
move fast; check the dates before trusting a detail.

The sections from "Spike results" on were written while the code was a
throwaway under `spike/jj/` on a branch, and they keep the names it had
then. The forge-side service they call `jjforge` is now `cmd/sprinkle-jj`
in this repository, with tests; `jjbridge` became its `internal/bridge`
package, and `jjfront`, which `jjforge` replaced, was dropped. How to run
it today is in [../jj.md](../jj.md).

## What this is for

Jujutsu (jj) keeps things Git has no place for: the operation log (every
change to the repository, undoable), the history of how each change evolved,
conflicts stored in commits, and working-copy commits. Today all of that stays
on one machine. `jj git push` sends commits, which carry the change ID in a
header, and nothing else.

The goal is a forge repository you can open with jj from any machine and get
the same operation log, the same in-progress changes and the same undo
history, while the repository stays an ordinary Git repository for everyone
and everything else: `git clone`, the web UI, CI, mirrors.

## What already exists

**A server and a protocol, from the jj project.**
[`jj-vcs/jj-server`](https://github.com/jj-vcs/jj-server) is Apache-2.0 Rust.
It stores commits, trees, files and the operation log in a database and a blob
store and serves them over gRPC. Its README says the wire protocol and the
schemas still change without migrations. The protocol is written down as
protobuf files in `common/proto/`:

| Service | What it does |
|---|---|
| `BackendService` | Read and write commits, trees, files, symlinks; batch writes; resolve ID prefixes; register projects and repositories |
| `OpStoreService` | Read and write operations and views; get, update and reconcile operation heads; publish an operation |
| `WorkspaceService` | Track working-copy checkouts of a repository |
| `jj_server.v1.Workspaces` | A higher-level API for thin clients that do not link jj's library |
| `jj_server.v1.Admin` | Projects, stats, server info |

**A client that needs no fork of jj.** jj has no runtime plugins: it does not
run `jj-foo` from the path (that request was closed in favour of
`jj util exec`, which only spawns a process), and the extensions request is
still open. What jj does support is building your own `jj` binary on its
library: `CliRunner` lets a binary register storage backends, working-copy
types and subcommands. jj-server's client is exactly that. It links unmodified
jj 0.48.0, marks its repositories with the store type `jj_server`, and adds
`jj server init | clone | import-git | export-git | workspace | daemon`. The
library API is declared unstable, so a binary like this is re-pinned roughly
every month.

**A direction from upstream.** jj's roadmap has "RPC API" and "Open-source
cloud-based repos (server and daemon process)", modelled on Google's internal
setup: a database-backed server, and a local daemon that caches reads and
writes.

**The detail that makes this practical here.** In jj-server's current
milestone, object IDs are Git's. A file ID is the Git blob SHA-1, a tree ID the
Git tree SHA-1, and a commit ID the SHA-1 of a Git commit with jj's extra
headers (`change-id`, and `jj:trees` for a conflicted commit). View and
operation IDs are the first 16 bytes of a SHA-1 over a canonical encoding, and
the server computes them. They plan to move off Git hashes later for very
large trees, and the ID fields are already variable-length for that.

## How much of the Rust server can be used as it is

The server is about 208,000 lines of Rust. It is a library as well as a
binary, and storage sits behind two traits: `MetadataStore` (76 methods;
implementations for memory, SQLite, Postgres, Spanner) and `BlobStore`
(memory, local disk, S3, GCS). Three ways to use it, from most reuse to least:

### A. Run it unchanged, next to the forge (recommended)

`jj-server` runs as a second process with SQLite and a local blob directory,
listening on loopback only. The forge owns everything around it:

- **Front door.** The forge accepts the gRPC calls, checks the caller's forge
  access token and their access to the repository, and passes the call on to
  jj-server with a token only the forge knows.
- **Provisioning.** One jj-server project and repository per forge
  repository, created when a repository is switched to jj storage.
- **Git bridge.** Keeps the forge's bare Git repository and jj-server in
  step, both ways. See below.

Reuse: all of it, including the part that is hardest to rewrite, the merge of
divergent operation heads, which runs jj's own library inside the server.
When upstream changes the protocol, we update a binary and a proxy, not a
reimplementation.

Costs: a second binary to ship and supervise (the forge is one static Go
binary today), objects stored twice (once in Git, once in jj-server's store),
and a bridge that has to be right.

### B. Our own Rust binary on their library, storing into Git

A small Rust program in this project links `jj_server` as a library and gives
it a `BlobStore` that reads and writes the bare Git repository, so file
contents are stored once. Commits and trees would still be rows in the
metadata store, so the bridge is still needed for those. This removes about
half of the duplication for a Rust build in the project and a dependency on
an internal trait that upstream does not promise to keep. Worth doing only if
duplicate storage turns out to hurt.

### C. Reimplement the services in Go

The forge serves the gRPC services itself, with Git as the object store and
new tables for operations, views and heads. One binary, no duplication, no
bridge: a commit written through jj is a Git object at once.

Reused from upstream: the `.proto` files (generate Go from them), the hashing
rules (`server/src/hash_utils`, about 1,500 lines, with tests that serve as
vectors), the SQL schemas as a reference, and their client and smoke test as
the conformance check.

Not reusable: the operation-head merge. It is about 10,000 lines on top of
41,000 lines of adapters into jj's library. A Go server would have to answer
"the client must resolve this" every time, which the protocol allows but their
notes warn can loop, or call out to a Rust helper, which brings back the
second binary. And every protocol change upstream becomes our work.

### Recommendation

Start with A. It is the only option where the hard parts are someone else's
tested code, and it is the cheapest way to find out whether the workflow is
worth having at all. C stays open as the long-term shape if the protocol
settles and the second process proves annoying; nothing in A blocks it,
because the client and the wire contract are the same.

## Design (option A)

### Mapping

| jj-server | Forge |
|---|---|
| Project | One per forge repository (a project is jj-server's confidentiality boundary, so repositories never share objects) |
| Repository | One per forge repository to begin with; more later, for example one per user or agent, sharing the project's objects |
| Workspace | As jj-server defines it; the forge does not interpret it |
| Bookmark in the view | Git branch |
| Commit, tree, file | Git objects with the same IDs |
| Operation, view, operation heads | Stay in jj-server; the forge reads them to show an operation log |

A repository opts in with a setting (`repo jj enable NAME`). Repositories
without it are untouched.

### The Git bridge

Because IDs are Git's, the bridge copies objects without translating them.

- **jj to Git.** When an operation is published, the forge reads the new view,
  fetches the commits, trees and files it does not have yet from jj-server,
  writes them as Git objects, checks that each lands on the ID jj-server
  gave it, and moves the Git branches to match the bookmarks. Then it runs
  the usual post-receive path, so hooks, webhooks, CI and mirrors behave as
  they do after a `git push`.
- **Git to jj.** After a `git push`, the forge writes the new objects into
  jj-server and publishes an operation that moves the bookmarks, the way
  `jj git import` does locally.
- **Rules.** Branch protection and the pre-receive checks apply to both
  directions; a bookmark move the forge would refuse as a push is refused as
  a publish. Hidden jj commits (working-copy commits, abandoned changes) are
  written to Git under a `refs/jj/` namespace that clones do not fetch, so
  Git's garbage collection keeps them without showing them.
- **Conflicted commits.** jj-server gives these a Git-shaped commit with
  extra headers. They can be stored, but Git tools will show only one side.
  The web UI should say so on such a commit.

Open question: whether to bridge on every publish, or only when a bookmark
moves. The second is much less traffic, since most jj operations only touch
working-copy commits.

### Access

- The client sends the forge access token as the bearer token.
- The forge maps every call to a forge repository through the jj-server
  repository ID and applies the same read and write checks as for Git.
  Unknown and unreadable repositories look the same, as everywhere else.
- jj-server itself listens on loopback with one static token. Nothing reaches
  it except the forge.

### Transport

gRPC needs HTTP/2 end to end. Options: serve it on the forge's HTTP port with
h2c behind the proxy, or a separate port. Both the Caddy front door and the
Cloudflare tunnel in front of the public instance have to pass gRPC; neither
has been tried. SSH is not an option for the stock client.

### Client

Upstream's `jj` build, unchanged: `jj server clone --server URL REPO DIR`.
The forge's part is making that easy: show the command on the repository
page, and offer the binary as a release asset or point at upstream's.

### In the forge's own UI

Later, and only if the rest works: an operation log tab, change IDs next to
commit IDs, and the evolution of a change.

## Risks

- **Moving target.** Protocol and schemas change without migrations. Until
  that stops, this is experimental and off by default, and a jj-enabled
  repository must always be recoverable from its Git side alone.
- **The bridge is the new place for bugs.** A lost update between the two
  stores is the failure to design against. The Git repository stays the
  source of truth for branches; jj-server's view is rebuilt from it if they
  disagree.
- **Two stores.** Double the disk for jj-enabled repositories.
- **Upstream plans to leave Git hashes** for large trees. When they do, the
  copy-without-translating bridge stops working for repositories that use the
  new format, and their own "continuous Git bridge" (planned, not built)
  becomes the thing to use or to follow.
- **License.** jj-server is Apache-2.0 and runs as a separate program, which
  is fine next to an MIT project. Vendoring its `.proto` files needs their
  notice kept.

## Spike

Goal: learn whether the workflow holds up, and what the bridge really has to
do, before designing further. Nothing is deployed to a real instance.

1. Build upstream's server and client and run them locally. Go through a
   session (init, describe, new, bookmark, a second clone, undo) and record
   which calls are made and in what order.
2. Check the claim this design rests on: export the repository to Git and
   confirm the commit, tree and blob IDs match what the server reported.
3. Put a minimal Go proxy in front (token check, pass-through) and confirm
   the client works through it, including through h2c.
4. Write the jj-to-Git half of the bridge for one repository and confirm a
   bookmark moved with jj shows up as a branch, with CI triggered.
5. Force two divergent operation heads from two clones and see what the
   server and client do.

Each step has a yes or no answer. A no at step 2 or 3 changes the design; a
no at step 5 is information about how careful the bridge has to be.

## Not verified

- Whether the client tolerates a proxy in the middle (step 3).
- gRPC through Caddy and the Cloudflare tunnel.
- How jj-server behaves under the operation-head merge when the other side is
  a bridge rather than a jj client.
- Anything about third-party jj hosting (ERSC, Tangled) and Gerrit's support
  for the change-ID header; none of it is relied on here.

## Spike results (2026-12-26)

Run locally against upstream's server, client and daemon built from
`44ce9be` (debug build, SQLite metadata, blobs on disk, daemon switched off
with `JJ_SERVER_USE_DAEMON=0`). Nothing was deployed.

| Step | Result |
|---|---|
| 1. A session against the server | Works. `jj server init --create`, edits, `describe`, `new`, `bookmark set`, then `jj server clone` into a second directory: the second clone has the files, the commits and the whole operation log. |
| 2. IDs are Git's | Yes. `jj server export-git` produced a repository that passes `git fsck --full`; the commit ID jj printed is the Git commit ID, the commit carries the `change-id` header, and a blob ID equals `git hash-object` of the same bytes. |
| 3. A proxy in front | Works. A 60-line Go reverse proxy (h2c in, h2c out) that checks one bearer token and swaps it for the server's own passed clone, read, write and a streamed file read. Without the token the client fails; the user's token sent straight to the server fails. |
| 4. jj-to-Git bridge | Works, jj to Git only. See "Step 4" below. |
| 5. Concurrent writers | Mixed. See below. |

What the client calls, from the proxy's log of a clone plus one write (141
calls): `ReadOperation` 55, `ReadCommit` 31, `ReadView` 26, `ReadTree` 6,
`UpdateWorkspace` 4, `ListCommits` 4, `ReconcileOpHeads` 3, `ReadFile` 3,
`GetOpHeads` 2, `BatchWrite` 2, `WriteView` 1, `WriteOperation` 1. Writes go
through `BatchWrite`; the client reconciles heads on every load.

Things learned that change the design:

- **The repository ID is in the request body, not the path or a header.** The
  front door cannot check access per repository from the URL. It has to
  decode each request message, so it needs Go code generated from upstream's
  `.proto` files after all, and every new RPC upstream adds is a call the
  front door must know how to authorize (refuse unknown ones).
- **Two workspaces writing at the same moment do not end cleanly.** Six
  rounds of `jj describe` run simultaneously from two clones of one
  repository gave: operation heads reconciled by the server every time (five
  "reconcile divergent operations" entries), but also 5 failed commands
  ("Failed to load the repo", "Newly-created commit ... already exists",
  "Unexpected error from backend") and one change left with five divergent
  commits. Upstream's own notes say sibling workspaces on one repository
  contend and recommend a repository per writer inside one project. For the
  forge that means: one jj-server repository per user (or per agent) under
  the forge repository's project, not one shared repository. It also means
  the Git bridge must never write at the same moment as a client, or it
  becomes one of those colliding writers.
- **The chatty read path is why upstream ships a daemon.** With the daemon
  off the client re-reads operations constantly (538 `ReadOperation` calls
  in the session of step 1 and 5). Over a real network the daemon matters.

Where it ran: the server's database and blobs, the working copies and the
jj configuration were all under `/tmp` (tmpfs). Only the binaries and the
cargo build directory were on the NFS home. So the failures in step 5 are not
SQLite on NFS.

### Step 4 (2026-12-26)

Code is in `spike/jj/` on this branch: its own Go module, so the forge's
module gains no dependencies. `proto/` is upstream's three core `.proto`
files, `pb/` the Go generated from them.

**`cmd/jjbridge`, jj to Git.** Reads the repository's operation head, its
view, then every commit, tree, file and symlink the view reaches that Git
does not have, and writes each as a Git object. Every object is checked to
land on the ID jj-server gave it. Bookmarks become branches; visible heads
without a bookmark go under `refs/jj/heads/`. With `-push` it then pushes
the branches to the forge as an ordinary `git push`.

- A repository with a merge, an executable file, a symlink, a file name with
  a space, nested directories and a 300 KB binary came out with the same
  branch IDs as upstream's own `jj server export-git`, and passes
  `git fsck --full`.
- A second run wrote only the new objects.
- Pushed into a local forge, the branches arrived, the repository's
  `post-receive.d` hook fired for each, and the forge's API listed the
  commits. Pushing as a client means branch protection and every
  pre-receive rule apply to jj writes without new code. That is the design
  to keep: the bridge is a Git client of the forge, not a writer into its
  repositories.
- It refuses to bridge while the repository has more than one operation
  head, and it only ever reads from jj-server.
- Not written: conflicted commits and signed commits (it reports and leaves
  that bookmark alone), deleting a branch when a bookmark is deleted,
  force-moves, and the whole Git-to-jj direction.

**`cmd/jjfront`, the front door.** A gRPC reverse proxy that decodes the
first message of each call, finds the project and repository IDs in it, and
passes the call only if the caller's token may use them.

- With three tokens: the owner cloned and wrote; another user's token got
  the same failure for the owner's repository as for one that does not
  exist; creating a repository was refused to a normal token and allowed to
  the admin one.
- One call, `UpdateWorkspace`, carries its repository ID one level down in
  the message. The first version refused it as unscoped; the check now
  looks one level in. Every other request in the three core files has the
  ID at the top. Calls the front door does not know are refused.
- It assumes the first message is not compressed (it refuses otherwise);
  the client did not compress in any run.

Not yet tried: the Git-to-jj direction, gRPC through Caddy and the
Cloudflare tunnel, the client's daemon through the front door, a release
build's speed, the higher-level `Workspaces` and `Admin` services (not
vendored; the front door refuses them).

### Toward a trial on code-mesh (2026-12-26)

Still all local (throwaway forge, release builds of upstream's server and
client, Caddy in front). Nothing is installed on a real instance.

**The model that came out of the concurrency result.** One jj-server
*project* per forge repository, and inside it one jj *repository* per forge
user. Everyone's commits sit in the project's shared pool; each user has
their own bookmarks and operation log, so two people never write the same
operation log. Git on the forge stays the meeting point, as it is today.

**`cmd/jjforge`** is the whole forge side in one process:

- *Front door.* As `jjfront`, but it asks the forge instead of a policy
  file: a call passes if the token belongs to a forge user who may push to
  the forge repository behind the ID, and a repository ID must be the
  caller's own. Answers are cached for 30 seconds. Creating and deleting
  repositories is refused to clients; the service does that itself.
- *Provisioning.* `POST /jj/v1/repos/<forge repo>` with a forge token
  returns the caller's jj repository for it, created on first use from the
  forge's branches. `bin/jj-forge-clone` wraps that and the clone.
- *Sync,* every few seconds per user. jj to Git: bookmarks the user moved
  are pushed as branches (a new branch, a fast-forward, or a rewrite of a
  branch nobody else has moved, which is what `jj git push` does). Git to
  jj: when the forge's branches change, upstream's own `import-git` brings
  them into each user's repository.

It needs nothing from the forge's code or disk: it checks tokens over the
forge's HTTP API and fetches and pushes as a Git client.

What was run, with two forge users and a third without access:

| Case | Result |
|---|---|
| Provisioning: no token, no access, a repository that does not exist | 404 each, same body |
| Each user clones their own repository; one tries the other's | Own works; the other's fails like a missing one |
| A moves `main` with jj | On the forge within the interval; B's `main` follows |
| B creates a bookmark | New branch on the forge |
| A plain `git push` to `main` | Both users' `main` follows; the commit keeps its ID |
| Git and jj move `main` differently | Not pushed; B gets a conflicted bookmark, rebases, and the push goes through |
| A branch is deleted on the forge | Stays deleted (the first version pushed it back out of a stale bookmark; fixed) |
| B rewords a pushed commit | Forced update with a lease |
| Git moves B's branch, then B rewords without seeing it | Git's commit survives; B gets a conflicted bookmark |
| Ten quick commits on `main` while Git pushes another branch | No failed command, nothing divergent, nothing conflicted |
| Import running while the user commits (six rounds) | No failed command; the server merged the operations each time |
| Restart of the service | State kept |
| Through Caddy: cleartext HTTP/2, and TLS | Both work, including a 3 MB file both ways |
| One hostname for the forge and jj, split by path in Caddy | Works: `/jj/v1/*` and `/jj_server.*` go to jjforge, the rest to the forge |
| The client's caching daemon through the front door | Works |
| Release build | Clone 0.15 s, `log` and `describe` 0.03 s each, on loopback |

So the step-5 failures were about two writers on *one* repository. An
importer writing bookmarks into a repository while its owner commits did
not reproduce them.

Known limits of what is built:

- ~~Pushes go out under the service's token.~~ Fixed the same day: each
  user's bookmarks are pushed with that user's own forge token, which the
  front door sees on every call and keeps in memory only. The service's
  token is now only used to fetch, and a read-only one is enough (tested
  with one that the forge refuses pushes from). After a restart a pending
  push waits for the user's next jj command.
- **A branch rewritten or force-pushed on the forge conflicts everyone
  else's copy of that bookmark.** Upstream's importer does not know a
  bookmark was only following the forge, so it records old and new as a
  conflict. Fixing it means writing the view ourselves instead of calling
  `import-git`.
- Deleting a bookmark does not delete the branch, and a branch deleted on
  the forge leaves its bookmark behind.
- Conflicted and signed commits are not bridged.
- A bookmark moved in the second between the push and the import can show
  up as conflicted until the next round.
- Sync is a poll, not a hook: a few seconds of lag, and a `git fetch` per
  forge repository per round.
- Three copies of every object: jj-server's store, the service's mirror,
  the forge's repository.
- Anyone who may push to a forge repository can read every commit in its
  project by ID, bookmarked or not, including other users' work in
  progress.
- Not tried: Cloudflare's tunnel (code-mesh does not need it), more than
  two users, large repositories, a jj-server upgrade across a schema change
  (upstream promises none).

**What a trial on code-mesh takes** (`deploy/install.sh` does the guest
part; none of it has been run):

1. In the code-mesh guest: upstream's `jj-server` on loopback with SQLite
   and blobs under `/var/lib/jjforge`, and `jjforge` on port 28081, both as
   a new `jjforge` system user. The guest is Debian 13 like the build
   machine, has 18 GB free, and the two ports are unused.
2. A forge token for the service to fetch and push with, in
   `/etc/jjforge/forge.token`.
3. In the hub Caddy, inside the existing `code.bcc.sh` block, send
   `/jj/v1/*` and `/jj_server.*` to `h2c://10.115.0.54:28081` with
   `flush_interval -1`. No new hostname, so no DNS change.
4. On the laptop: upstream's `jj` build under another name (`jjs`), a forge
   token in a file named by `JJ_SERVER_CLIENT_AUTH_TOKEN_FILE`, and
   `jj-forge-clone https://code.bcc.sh owner/repo`.

To undo: `deploy/install.sh uninstall code-mesh`, remove the Caddy lines.
The forge's own data is never written except through ordinary pushes.

### Installed on code-mesh (2026-12-26)

`deploy/install.sh code-mesh https://code.bcc.sh` ran; the hub and hub2
Caddy send `/jj/v1/*` and `/jj_server.*` on `code.bcc.sh` to it; the
guest's port allowlist (protectinator) admits 28081. On a scratch
repository, `erewhon/jj-trial`: clone through the name 0.33 s, `describe`
0.15 s, a moved `main` on the forge within the interval, and a plain Git
push visible from jj. The guest had no curl (the script no longer needs
it), and the first attempt failed because only one of the two hubs had
been redeployed.

