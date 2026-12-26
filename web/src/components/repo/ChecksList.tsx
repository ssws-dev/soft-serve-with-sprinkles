import { useState } from 'react'
import { useChecks } from '../../lib/queries'
import { Empty, ErrorState, Spinner } from '../ui'
import { CheckRow } from './CommitStatus'

// ChecksList is a repository's CI history: every status reported for any of
// its commits, newest first. Each row names its commit and can open the
// run's log in place.
export default function ChecksList({
  repo,
  onOpenCommit,
}: {
  repo: string
  onOpenCommit: (sha: string) => void
}) {
  const [page, setPage] = useState(1)
  const query = useChecks(repo, page)
  const checks = query.data?.checks ?? []

  return (
    <div className="space-y-4">
      {query.isLoading && <Spinner />}
      {query.error && <ErrorState message={(query.error as Error).message} />}
      {query.data && checks.length === 0 && (
        <Empty>
          <p>
            {page > 1 ? 'No older checks.' : 'No checks have been reported for this repository.'}
          </p>
        </Empty>
      )}

      {checks.length > 0 && (
        <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
          {checks.map((c) => (
            <CheckRow
              key={`${c.sha}/${c.context}`}
              repo={repo}
              sha={c.sha}
              status={c}
              lead={
                <button
                  type="button"
                  onClick={() => onOpenCommit(c.sha)}
                  className="flex min-w-0 items-baseline gap-2 text-left hover:text-raspberry"
                  title="Open this commit"
                >
                  <span className="font-mono text-xs text-neutral-400">{c.shortSha}</span>
                  <span className="truncate text-neutral-800">
                    {c.summary || '(commit no longer in this repository)'}
                  </span>
                </button>
              }
            />
          ))}
        </div>
      )}

      {(page > 1 || query.data?.hasMore) && (
        <div className="flex items-center justify-between text-sm">
          <button
            type="button"
            disabled={page <= 1}
            onClick={() => setPage((p) => Math.max(1, p - 1))}
            className="rounded-lg px-3 py-1.5 text-neutral-600 hover:bg-neutral-100 disabled:opacity-40"
          >
            ← Newer
          </button>
          <span className="text-neutral-400">Page {page}</span>
          <button
            type="button"
            disabled={!query.data?.hasMore}
            onClick={() => setPage((p) => p + 1)}
            className="rounded-lg px-3 py-1.5 text-neutral-600 hover:bg-neutral-100 disabled:opacity-40"
          >
            Older →
          </button>
        </div>
      )}
    </div>
  )
}
