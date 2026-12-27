import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { runWipCI, useWip, useWipDiff } from '../../lib/queries'
import type { WipCI, WipCommit, WipStack, WipUser } from '../../lib/schemas'
import { cx, Empty, relativeTime, Spinner } from '../ui'
import DiffView from '../DiffView'
import { ChangeId } from './ChangeId'

// WorkInProgress shows what people have in Jujutsu that is on no branch yet:
// each person's stacks of changes, newest first, and where each stack starts.
// A change opens in place to show what it does.
// Where the companion has a CI runner, a change can be run from here before
// it is on any branch, and shows how its last run went.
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
        <UserWork
          key={u.user}
          repo={repo}
          user={u}
          canRun={query.data?.ci === true}
          onOpenCommit={onOpenCommit}
        />
      ))}
    </div>
  )
}

function UserWork({
  repo,
  user,
  canRun,
  onOpenCommit,
}: {
  repo: string
  user: WipUser
  canRun: boolean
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
        <Stack
          key={s.commits[0].id}
          repo={repo}
          stack={s}
          canRun={canRun}
          onOpenCommit={onOpenCommit}
        />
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
  canRun,
  onOpenCommit,
}: {
  repo: string
  stack: WipStack
  canRun: boolean
  onOpenCommit: (sha: string) => void
}) {
  const branches = stack.base_branches ?? []
  return (
    <div className="overflow-hidden rounded-lg border border-black/5 bg-white">
      <ul className="divide-y divide-black/5">
        {stack.commits.map((c) => (
          <CommitRow key={c.id} repo={repo} commit={c} canRun={canRun} />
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

const CI_GLYPHS: Record<WipCI['state'], { glyph: string; className: string; label: string }> = {
  success: { glyph: '✓', className: 'text-emerald-600', label: 'passed' },
  failure: { glyph: '✗', className: 'text-red-600', label: 'failed' },
  error: { glyph: '✗', className: 'text-red-600', label: 'did not finish' },
  pending: { glyph: '●', className: 'text-amber-500', label: 'running' },
}

function CommitRow({
  repo,
  commit: c,
  canRun,
}: {
  repo: string
  commit: WipCommit
  canRun: boolean
}) {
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
          {c.ci && (
            <span
              title={`CI ${CI_GLYPHS[c.ci.state].label}`}
              aria-label={`CI ${CI_GLYPHS[c.ci.state].label}`}
              className={cx('text-sm font-bold', CI_GLYPHS[c.ci.state].className)}
            >
              {CI_GLYPHS[c.ci.state].glyph}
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
      {open && <ChangeDiff repo={repo} commit={c} canRun={canRun} />}
    </li>
  )
}

// ChangeDiff is what one change does: the rest of its description, the files
// it touches and the patch. It is asked for when the row is opened.
// ChangeCI is the line about CI under an open change: how the last run went,
// and the button that asks for one. A change is run as it is now; a rewrite
// of it is a new commit and starts without a result.
function ChangeCI({ repo, commit }: { repo: string; commit: WipCommit }) {
  const client = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const ci = commit.ci
  const running = ci?.state === 'pending'
  const run = async () => {
    setBusy(true)
    setProblem(await runWipCI(repo, commit.id))
    setBusy(false)
    await client.invalidateQueries({ queryKey: ['wip', repo] })
  }
  return (
    <div className="flex flex-wrap items-center gap-3 text-xs text-neutral-500">
      <button
        type="button"
        disabled={busy || running}
        onClick={run}
        className="rounded border border-black/10 bg-white px-2.5 py-1 font-medium text-neutral-700 hover:bg-neutral-50 disabled:opacity-50"
      >
        {ci && !running ? 'Run CI again' : 'Run CI'}
      </button>
      {ci && (
        <span>
          <span className={cx('font-bold', CI_GLYPHS[ci.state].className)}>
            {CI_GLYPHS[ci.state].glyph}
          </span>{' '}
          CI {CI_GLYPHS[ci.state].label}
          {ci.description && <> — {ci.description}</>}
          {ci.by && <>, asked for by {ci.by}</>},{' '}
          {relativeTime(new Date(ci.updated_at * 1000).toISOString())}
          {ci.target_url && (
            <>
              {' · '}
              <a
                href={ci.target_url}
                target="_blank"
                rel="noreferrer"
                className="text-raspberry hover:underline"
              >
                details ↗
              </a>
            </>
          )}
        </span>
      )}
      {problem && <span className="text-red-600">{problem}</span>}
    </div>
  )
}

function ChangeDiff({
  repo,
  commit,
  canRun,
}: {
  repo: string
  commit: WipCommit
  canRun: boolean
}) {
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
      {canRun && <ChangeCI repo={repo} commit={commit} />}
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
