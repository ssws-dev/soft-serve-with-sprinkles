import { useState } from 'react'
import { useWip, useWipDiff } from '../../lib/queries'
import type { WipCommit, WipStack, WipUser } from '../../lib/schemas'
import { cx, Empty, relativeTime, Spinner } from '../ui'
import DiffView from '../DiffView'
import { ChangeId } from './ChangeId'

// WorkInProgress shows what people have in Jujutsu that is on no branch yet:
// each person's stacks of changes, newest first, and where each stack starts.
// A change opens in place to show what it does.
// It is there only on a server with the jj companion service, for a
// repository somebody has used with jj, and for people who may push to it.
export default function WorkInProgress({
  repo,
  onOpenCommit,
}: {
  repo: string
  onOpenCommit: (sha: string) => void
}) {
  const query = useWip(repo)
  if (query.isLoading) return <Spinner />
  const users = query.data?.users ?? []
  const busy = users.filter((u) => u.stacks.length > 0 || u.bookmarks.length > 0 || u.settling)
  if (busy.length === 0) {
    return <Empty>Nothing in progress: everything in Jujutsu is on a branch.</Empty>
  }
  return (
    <div className="space-y-6">
      {busy.map((u) => (
        <UserWork key={u.user} repo={repo} user={u} onOpenCommit={onOpenCommit} />
      ))}
    </div>
  )
}

function UserWork({
  repo,
  user,
  onOpenCommit,
}: {
  repo: string
  user: WipUser
  onOpenCommit: (sha: string) => void
}) {
  return (
    <section aria-label={`work in progress by ${user.user}`} className="space-y-3">
      <h3 className="text-sm font-semibold text-neutral-800">{user.user}</h3>
      {user.settling && (
        <p className="text-xs text-neutral-500">
          Two of this person&apos;s jj commands overlapped; their next command settles it.
        </p>
      )}
      {user.stacks.map((s) => (
        <Stack key={s.commits[0].id} repo={repo} stack={s} onOpenCommit={onOpenCommit} />
      ))}
      {user.bookmarks.length > 0 && (
        <ul className="space-y-1 text-xs text-neutral-500">
          {user.bookmarks.map((b) => (
            <li key={b.name}>
              <code className="rounded bg-neutral-100 px-1.5 py-0.5">{b.name}</code>{' '}
              {bookmarkNote(b.state)}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function bookmarkNote(state: string): string {
  switch (state) {
    case 'new':
      return 'is not a branch on the forge yet'
    case 'differs':
      return 'points somewhere else than the branch on the forge'
    case 'conflicted':
      return 'is conflicted: it was moved here and on the forge'
    default:
      return state
  }
}

function Stack({
  repo,
  stack,
  onOpenCommit,
}: {
  repo: string
  stack: WipStack
  onOpenCommit: (sha: string) => void
}) {
  const branches = stack.base_branches ?? []
  return (
    <div className="overflow-hidden rounded-lg border border-black/5 bg-white">
      <ul className="divide-y divide-black/5">
        {stack.commits.map((c) => (
          <CommitRow key={c.id} repo={repo} commit={c} />
        ))}
      </ul>
      <div className="border-t border-black/5 bg-neutral-50 px-4 py-2 text-xs text-neutral-500">
        {stack.more ? (
          'and more below'
        ) : stack.base ? (
          <>
            on top of{' '}
            {branches.length > 0 ? (
              branches.map((b) => (
                <code key={b} className="mr-1 rounded bg-neutral-100 px-1.5 py-0.5">
                  {b}
                </code>
              ))
            ) : (
              <button
                type="button"
                className="underline"
                onClick={() => onOpenCommit(stack.base as string)}
              >
                {(stack.base as string).slice(0, 7)}
              </button>
            )}
          </>
        ) : null}
      </div>
    </div>
  )
}

function CommitRow({ repo, commit: c }: { repo: string; commit: WipCommit }) {
  const [open, setOpen] = useState(false)
  const workspaces = c.working_copy ?? []
  const bookmarks = c.bookmarks ?? []
  return (
    <li>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="flex w-full items-center justify-between gap-3 px-4 py-2.5 text-left text-sm hover:bg-neutral-50"
      >
        <div className="flex min-w-0 items-start gap-2">
          <span aria-hidden className="mt-0.5 w-3 shrink-0 text-xs text-neutral-400">
            {open ? '▾' : '▸'}
          </span>
          <div className="min-w-0">
            <div
              className={cx('truncate', c.subject ? 'text-neutral-800' : 'italic text-neutral-400')}
            >
              {c.subject || '(no description yet)'}
            </div>
            <div className="mt-0.5 text-xs text-neutral-400">
              {c.author} · {relativeTime(new Date(c.when * 1000).toISOString())}
            </div>
          </div>
        </div>
        <span className="flex shrink-0 items-center gap-2 text-xs">
          {workspaces.length > 0 && (
            <span title={`Working copy of ${workspaces.join(', ')}`} className="text-neutral-500">
              being edited
            </span>
          )}
          {c.conflict && <span className="text-red-600">conflict</span>}
          {c.empty && <span className="text-neutral-400">empty</span>}
          {bookmarks.map((b) => (
            <code key={b} className="rounded bg-neutral-100 px-1.5 py-0.5 text-neutral-500">
              {b}
            </code>
          ))}
          <ChangeId id={c.change_id} />
          <code className="rounded bg-neutral-100 px-2 py-0.5 text-neutral-500">
            {c.id.slice(0, 7)}
          </code>
        </span>
      </button>
      {open && <ChangeDiff repo={repo} commit={c} />}
    </li>
  )
}

// ChangeDiff is what one change does: the rest of its description, the files
// it touches and the patch. It is asked for when the row is opened.
function ChangeDiff({ repo, commit }: { repo: string; commit: WipCommit }) {
  const q = useWipDiff(repo, commit.id, true)
  if (q.isLoading) {
    return (
      <div className="border-t border-black/5 px-4 py-3">
        <Spinner />
      </div>
    )
  }
  const d = q.data
  if (!d) {
    return (
      <p className="border-t border-black/5 px-4 py-3 text-xs text-neutral-500">
        {commit.conflict
          ? 'No diff: this change has a conflict that has to be resolved first.'
          : 'No diff yet. A change shows up here a few seconds after it is made.'}
      </p>
    )
  }
  const body = d.description.split('\n').slice(1).join('\n').trim()
  return (
    <div className="space-y-3 border-t border-black/5 bg-neutral-50 px-4 py-3">
      {body && <pre className="whitespace-pre-wrap font-sans text-sm text-neutral-600">{body}</pre>}
      {d.files.length === 0 ? (
        <p className="text-xs text-neutral-500">This change touches no files.</p>
      ) : (
        <>
          <div className="text-xs text-neutral-500">
            <span className="text-green-700">+{d.stats.additions}</span>{' '}
            <span className="text-red-700">−{d.stats.deletions}</span> in {d.stats.files} file
            {d.stats.files === 1 ? '' : 's'}
          </div>
          <ul className="overflow-hidden rounded-lg border border-black/5 bg-white text-sm">
            {d.files.map((f) => (
              <li
                key={f.name}
                className="flex items-center justify-between gap-3 border-b border-black/5 px-3 py-1.5 last:border-0"
              >
                <span className="min-w-0 truncate">
                  <span
                    className={cx(
                      'mr-2 text-xs font-medium',
                      f.status === 'added' && 'text-green-700',
                      f.status === 'deleted' && 'text-red-700',
                      f.status !== 'added' && f.status !== 'deleted' && 'text-neutral-400',
                    )}
                  >
                    {f.status}
                  </span>
                  <span className="font-mono text-neutral-700">
                    {f.oldName ? `${f.oldName} → ${f.name}` : f.name}
                  </span>
                </span>
                <span className="shrink-0 font-mono text-xs">
                  {f.binary ? (
                    <span className="text-neutral-400">binary</span>
                  ) : (
                    <>
                      <span className="text-green-700">+{f.additions}</span>{' '}
                      <span className="text-red-700">−{f.deletions}</span>
                    </>
                  )}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {d.patch.trim() && <DiffView patch={d.patch} />}
      {d.truncated && (
        <p className="text-xs text-neutral-500">
          The diff is long, so only its first part is shown. The counts above cover all of it.
        </p>
      )}
    </div>
  )
}
