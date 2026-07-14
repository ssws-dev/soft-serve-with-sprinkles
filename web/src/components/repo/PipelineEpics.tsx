import { useEpics } from '../../lib/queries'
import { cx, Empty, ErrorState, relativeTime, Spinner } from '../ui'

// PipelineEpics lists the forge pipeline decision chains in a repo (one per
// epic, read from refs/pipeline/*), each opening its full timeline.
export default function PipelineEpics({
  repo,
  onOpen,
}: {
  repo: string
  onOpen: (slug: string) => void
}) {
  const query = useEpics(repo)

  return (
    <div className="space-y-4">
      {query.isLoading && <Spinner />}
      {query.error && <ErrorState message={(query.error as Error).message} />}

      {query.data && query.data.epics.length === 0 && (
        <Empty>No pipeline runs recorded in this repo.</Empty>
      )}

      {query.data && query.data.epics.length > 0 && (
        <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
          {query.data.epics.map((epic) => (
            <button
              key={epic.slug}
              type="button"
              onClick={() => onOpen(epic.slug)}
              className="flex w-full flex-wrap items-center gap-2 border-b border-black/5 px-4 py-3 text-left last:border-0 hover:bg-neutral-50"
            >
              <code className="rounded bg-neutral-100 px-2 py-0.5 text-sm font-medium text-neutral-700">
                {epic.slug}
              </code>
              {epic.approved != null && (
                <span
                  className={cx(
                    'rounded-full px-2 py-0.5 text-xs font-medium ring-1 ring-inset',
                    epic.approved
                      ? 'bg-emerald-50 text-emerald-700 ring-emerald-200'
                      : 'bg-neutral-100 text-neutral-500 ring-neutral-200',
                  )}
                >
                  {epic.approved ? 'approved' : 'pending'}
                </span>
              )}
              {epic.restatedGoal && (
                <span className="min-w-0 flex-1 truncate text-sm text-neutral-600">
                  {epic.restatedGoal}
                </span>
              )}
              <span className="ml-auto flex items-center gap-3 text-xs text-neutral-400">
                {epic.waves} wave{epic.waves === 1 ? '' : 's'}
                <span>{relativeTime(epic.updatedAt)}</span>
              </span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
