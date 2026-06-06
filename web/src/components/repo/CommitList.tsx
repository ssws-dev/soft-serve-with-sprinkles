import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useLog } from '../../lib/queries'
import { Empty, ErrorState, relativeTime, Spinner } from '../ui'

export default function CommitList({ repo, refName }: { repo: string; refName: string }) {
  const [page, setPage] = useState(1)
  const log = useLog(repo, refName, page)
  const totalPages = log.data ? Math.max(1, Math.ceil(log.data.total / log.data.perPage)) : 1
  const commitLink = (sha: string) =>
    `/r/${repo}?${new URLSearchParams({ ref: refName, sha }).toString()}`

  return (
    <div className="space-y-4">
      {log.isLoading && <Spinner />}
      {log.error && <ErrorState message={(log.error as Error).message} />}
      {log.data && log.data.commits.length === 0 && <Empty>No commits on this ref.</Empty>}

      {log.data && log.data.commits.length > 0 && (
        <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
          {log.data.commits.map((c) => (
            <Link
              key={c.sha}
              to={commitLink(c.sha)}
              className="flex items-center justify-between gap-4 border-b border-black/5 px-4 py-3 last:border-0 hover:bg-neutral-50"
            >
              <div className="min-w-0">
                <div className="truncate font-medium text-neutral-800">{c.summary}</div>
                <div className="mt-0.5 text-xs text-neutral-400">
                  {c.author.name} · {relativeTime(c.when)}
                </div>
              </div>
              <code className="shrink-0 rounded bg-neutral-100 px-2 py-0.5 text-xs text-neutral-500">
                {c.shortSha}
              </code>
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
    </div>
  )
}
