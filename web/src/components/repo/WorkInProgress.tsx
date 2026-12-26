import { useWip } from '../../lib/queries'
import type { WipCommit, WipStack, WipUser } from '../../lib/schemas'
import { Empty, relativeTime, Spinner } from '../ui'
import { ChangeId } from './ChangeId'

// WorkInProgress shows what people have in Jujutsu that is on no branch yet:
// each person's stacks of changes, newest first, and where each stack starts.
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
        <UserWork key={u.user} user={u} onOpenCommit={onOpenCommit} />
      ))}
    </div>
  )
}

function UserWork({ user, onOpenCommit }: { user: WipUser; onOpenCommit: (sha: string) => void }) {
  return (
    <section aria-label={`work in progress by ${user.user}`} className="space-y-3">
      <h3 className="text-sm font-semibold text-neutral-800">{user.user}</h3>
      {user.settling && (
        <p className="text-xs text-neutral-500">
          Two of this person&apos;s jj commands overlapped; their next command settles it.
        </p>
      )}
      {user.stacks.map((s) => (
        <Stack key={s.commits[0].id} stack={s} onOpenCommit={onOpenCommit} />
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

function Stack({ stack, onOpenCommit }: { stack: WipStack; onOpenCommit: (sha: string) => void }) {
  const branches = stack.base_branches ?? []
  return (
    <div className="overflow-hidden rounded-lg border border-black/5 bg-white">
      <ul className="divide-y divide-black/5">
        {stack.commits.map((c) => (
          <CommitRow key={c.id} commit={c} />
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

function CommitRow({ commit: c }: { commit: WipCommit }) {
  const workspaces = c.working_copy ?? []
  const bookmarks = c.bookmarks ?? []
  return (
    <li className="flex items-center justify-between gap-3 px-4 py-2.5 text-sm">
      <div className="min-w-0">
        <div className={`truncate ${c.subject ? 'text-neutral-800' : 'italic text-neutral-400'}`}>
          {c.subject || '(no description yet)'}
        </div>
        <div className="mt-0.5 text-xs text-neutral-400">
          {c.author} · {relativeTime(new Date(c.when * 1000).toISOString())}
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
    </li>
  )
}
