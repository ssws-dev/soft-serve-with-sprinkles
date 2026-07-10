import { useCommitStatuses } from '../../lib/queries'
import type { CommitStatusState } from '../../lib/schemas'
import { cx, relativeTime } from '../ui'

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

// StatusList is the per-context detail for the commit page, with links out
// to each context's build log when the reporter provided one.
export function StatusList({ repo, sha }: { repo: string; sha: string }) {
  const query = useCommitStatuses(repo, sha)
  const statuses = query.data?.statuses ?? []
  if (statuses.length === 0) return null
  return (
    <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
      <div className="border-b border-black/5 bg-neutral-50 px-4 py-2 text-xs font-medium text-neutral-500">
        Checks
      </div>
      {statuses.map((s) => {
        const g = GLYPHS[s.state]
        return (
          <div
            key={s.context}
            className="flex flex-wrap items-center gap-2 border-b border-black/5 px-4 py-2 text-sm last:border-0"
          >
            <span className={cx('font-bold', g.className)}>{g.glyph}</span>
            <span className="font-medium text-neutral-800">{s.context}</span>
            {s.description && <span className="text-neutral-500">— {s.description}</span>}
            <span className="ml-auto flex items-center gap-3 text-xs text-neutral-400">
              {relativeTime(s.updatedAt)}
              {s.targetUrl && (
                <a
                  href={s.targetUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="text-raspberry hover:underline"
                >
                  details ↗
                </a>
              )}
            </span>
          </div>
        )
      })}
    </div>
  )
}
