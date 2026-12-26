import { useState, type ReactNode } from 'react'
import { useCommitStatuses } from '../../lib/queries'
import type { CommitStatus, CommitStatusState } from '../../lib/schemas'
import { cx, relativeTime } from '../ui'
import RunLog from './RunLog'

const GLYPHS: Record<CommitStatusState, { glyph: string; className: string; label: string }> = {
  success: { glyph: '✓', className: 'text-emerald-600', label: 'success' },
  failure: { glyph: '✗', className: 'text-red-600', label: 'failure' },
  error: { glyph: '✗', className: 'text-red-600', label: 'error' },
  pending: { glyph: '●', className: 'text-amber-500', label: 'pending' },
}

// StatusGlyph is the one-character CI verdict for a commit. Commits without
// statuses render nothing — the common case stays visually unchanged.
export function StatusGlyph({ repo, sha }: { repo: string; sha: string }) {
  const query = useCommitStatuses(repo, sha)
  const overall = query.data?.overall
  if (!overall) return null
  const g = GLYPHS[overall]
  const summary = (query.data?.statuses ?? []).map((s) => `${s.context}: ${s.state}`).join('\n')
  return (
    <span title={summary} className={cx('text-sm font-bold', g.className)}>
      {g.glyph}
    </span>
  )
}

// CheckRow is one status: its verdict, who reported it, and its links. A
// status whose CI run log the server can fetch gets a "show log" toggle
// that opens the log in place; every status keeps the link out that its
// reporter provided. `lead` goes before the context (the commit, in a list
// that spans commits).
export function CheckRow({
  repo,
  sha,
  status,
  lead,
}: {
  repo: string
  sha: string
  status: CommitStatus
  lead?: ReactNode
}) {
  // Opening a log is the reader's choice: nothing is fetched until then.
  const [open, setOpen] = useState(false)
  const g = GLYPHS[status.state]
  const showLog = status.hasLog && open
  return (
    <div className="border-b border-black/5 last:border-0">
      <div className="flex flex-wrap items-center gap-2 px-4 py-2 text-sm">
        <span className={cx('font-bold', g.className)} title={g.label}>
          {g.glyph}
        </span>
        {lead}
        <span className="font-medium text-neutral-800">{status.context}</span>
        {status.description && <span className="text-neutral-500">— {status.description}</span>}
        <span className="ml-auto flex items-center gap-3 text-xs text-neutral-400">
          {relativeTime(status.updatedAt)}
          {status.hasLog && (
            <button
              type="button"
              aria-expanded={showLog}
              onClick={() => setOpen((o) => !o)}
              className="text-raspberry hover:underline"
            >
              {showLog ? 'hide log' : 'show log'}
            </button>
          )}
          {status.targetUrl && (
            <a
              href={status.targetUrl}
              target="_blank"
              rel="noreferrer"
              className="text-raspberry hover:underline"
            >
              details ↗
            </a>
          )}
        </span>
      </div>
      {showLog && <RunLog repo={repo} sha={sha} context={status.context} />}
    </div>
  )
}

// StatusList is the per-context detail for the commit page.
export function StatusList({ repo, sha }: { repo: string; sha: string }) {
  const query = useCommitStatuses(repo, sha)
  const statuses = query.data?.statuses ?? []
  if (statuses.length === 0) return null
  return (
    <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
      <div className="border-b border-black/5 bg-neutral-50 px-4 py-2 text-xs font-medium text-neutral-500">
        Checks
      </div>
      {statuses.map((s) => (
        <CheckRow key={s.context} repo={repo} sha={sha} status={s} />
      ))}
    </div>
  )
}
