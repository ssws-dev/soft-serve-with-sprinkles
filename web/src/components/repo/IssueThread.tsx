import { useIssue } from '../../lib/queries'
import { Badge, CopyButton, cx, ErrorState, relativeTime, Spinner } from '../ui'
import Markdown from '../Markdown'

function StateBadge({ state }: { state: 'open' | 'closed' }) {
  return (
    <span
      className={cx(
        'inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium ring-1 ring-inset',
        state === 'open'
          ? 'bg-emerald-50 text-emerald-700 ring-emerald-200'
          : 'bg-violet-50 text-violet-700 ring-violet-200',
      )}
    >
      <span
        className={cx(
          'h-1.5 w-1.5 rounded-full',
          state === 'open' ? 'bg-emerald-500' : 'bg-violet-500',
        )}
      />
      {state}
    </span>
  )
}

export default function IssueThread({ repo, id }: { repo: string; id: string }) {
  const query = useIssue(repo, id)

  return (
    <div className="space-y-4">
      {query.isLoading && <Spinner />}
      {query.error && <ErrorState message={(query.error as Error).message} />}

      {query.data && (
        <>
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
              <StateBadge state={query.data.state} />
              <h2 className="text-lg font-bold tracking-tight text-neutral-900">
                {query.data.title}
              </h2>
              {query.data.labels.map((label) => (
                <Badge key={label}>{label}</Badge>
              ))}
            </div>
            <p className="text-xs text-neutral-400">
              <code className="rounded bg-neutral-100 px-1.5 py-0.5">{query.data.shortId}</code> ·
              opened by {query.data.author} {relativeTime(query.data.createdAt)}
            </p>
          </div>

          <div className="space-y-3">
            {query.data.comments.map((comment, i) => (
              <div
                key={`${comment.createdAt}-${i}`}
                className="overflow-hidden rounded-xl border border-black/5 bg-white"
              >
                <div className="flex flex-wrap items-center gap-2 border-b border-black/5 bg-neutral-50 px-4 py-2 text-xs text-neutral-500">
                  <span className="font-medium text-neutral-700">{comment.author}</span>
                  <span>{relativeTime(comment.createdAt)}</span>
                  {comment.edited && <span className="italic">· edited</span>}
                </div>
                <div className="px-4 py-3 text-sm">
                  <Markdown>{comment.body}</Markdown>
                </div>
              </div>
            ))}
          </div>

          <div className="flex flex-wrap items-center gap-2 rounded-xl border border-dashed border-black/10 px-4 py-3 text-xs text-neutral-500">
            <span>Join the discussion from your terminal:</span>
            <code className="rounded bg-neutral-100 px-2 py-1 text-neutral-600">
              git bug bug comment new {query.data.shortId}
            </code>
            <CopyButton value={`git bug bug comment new ${query.data.shortId}`} />
            <span>then push.</span>
          </div>
        </>
      )}
    </div>
  )
}
