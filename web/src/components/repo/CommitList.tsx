import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useLog } from '../../lib/queries'
import { useListNav } from '../../lib/useKeyboardNav'
import { cx, Empty, ErrorState, relativeTime, SignaturePill, Spinner } from '../ui'
import KeyboardHelp from '../KeyboardHelp'
import { StatusGlyph } from './CommitStatus'

const HELP: [string, string][] = [
  ['j / k', 'move down / up'],
  ['enter / l', 'open commit'],
  ['h / ←', 'back to files'],
  ['g g / G', 'first / last'],
  ['? / esc', 'help / close'],
]

export default function CommitList({ repo, refName }: { repo: string; refName: string }) {
  const navigate = useNavigate()
  const [page, setPage] = useState(1)
  const log = useLog(repo, refName, page)
  const commits = log.data?.commits ?? []
  const totalPages = log.data ? Math.max(1, Math.ceil(log.data.total / log.data.perPage)) : 1
  const commitLink = (sha: string) =>
    `/r/${repo}?${new URLSearchParams({ ref: refName, sha }).toString()}`

  const { index, containerRef, help, setHelp } = useListNav({
    count: commits.length,
    onActivate: (i) => {
      const c = commits[i]
      if (c) navigate(commitLink(c.sha))
    },
    onParent: () => navigate(`/r/${repo}?${new URLSearchParams({ ref: refName }).toString()}`),
  })

  return (
    <div className="space-y-4">
      {log.isLoading && <Spinner />}
      {log.error && <ErrorState message={(log.error as Error).message} />}
      {log.data && commits.length === 0 && <Empty>No commits on this ref.</Empty>}

      {commits.length > 0 && (
        <div
          ref={containerRef}
          className="overflow-hidden rounded-xl border border-black/5 bg-white"
        >
          {commits.map((c, i) => (
            <Link
              key={c.sha}
              to={commitLink(c.sha)}
              data-idx={i}
              className={cx(
                'flex items-center justify-between gap-4 border-b border-black/5 px-4 py-3 last:border-0',
                i === index ? 'bg-raspberry/10' : 'hover:bg-neutral-50',
              )}
            >
              <div className="min-w-0">
                <div className="truncate font-medium text-neutral-800">{c.summary}</div>
                <div className="mt-0.5 text-xs text-neutral-400">
                  {c.author.name} · {relativeTime(c.when)}
                </div>
              </div>
              <span className="flex shrink-0 items-center gap-2">
                <SignaturePill sig={c.signature} />
                <StatusGlyph repo={repo} sha={c.sha} />
                <code className="rounded bg-neutral-100 px-2 py-0.5 text-xs text-neutral-500">
                  {c.shortSha}
                </code>
              </span>
            </Link>
          ))}
        </div>
      )}

      {totalPages > 1 && (
        <div className="flex items-center justify-between text-sm">
          <button
            type="button"
            disabled={page <= 1}
            onClick={() => setPage((p) => Math.max(1, p - 1))}
            className="rounded-lg px-3 py-1.5 text-neutral-600 ring-1 ring-black/10 transition hover:bg-neutral-50 disabled:opacity-40"
          >
            ← Newer
          </button>
          <span className="text-neutral-400">
            Page {page} of {totalPages}
          </span>
          <button
            type="button"
            disabled={page >= totalPages}
            onClick={() => setPage((p) => p + 1)}
            className="rounded-lg px-3 py-1.5 text-neutral-600 ring-1 ring-black/10 transition hover:bg-neutral-50 disabled:opacity-40"
          >
            Older →
          </button>
        </div>
      )}

      {help && <KeyboardHelp rows={HELP} onClose={() => setHelp(false)} />}
    </div>
  )
}
