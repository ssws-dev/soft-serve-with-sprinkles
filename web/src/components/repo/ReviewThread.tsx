import { Link } from 'react-router-dom'
import { useReview, useReviews } from '../../lib/queries'
import type { Review } from '../../lib/schemas'
import { CopyButton, cx, relativeTime } from '../ui'
import Markdown from '../Markdown'

function StateBadge({ state }: { state: Review['state'] }) {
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
      {state === 'open' ? 'review open' : 'submitted'}
    </span>
  )
}

function VerdictBadge({ verdict }: { verdict: Review['verdict'] }) {
  if (!verdict) return null
  return (
    <span
      className={cx(
        'inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-medium ring-1 ring-inset',
        verdict === 'approved'
          ? 'bg-green-50 text-green-700 ring-green-200'
          : 'bg-red-50 text-red-700 ring-red-200',
      )}
    >
      {verdict === 'approved' ? '✓ approved' : '✗ changes requested'}
    </span>
  )
}

// ReviewThread renders the git-appraise review attached to a commit, if any.
// It renders nothing when the commit has no review — safe to embed on every
// commit page.
export default function ReviewThread({ repo, revision }: { repo: string; revision: string }) {
  const query = useReview(repo, revision)
  if (!query.data) return null
  const review = query.data
  const commentCmd = `git appraise comment -m "…" ${review.shortRevision}`

  return (
    <div className="space-y-3">
      <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
        <div className="flex flex-wrap items-center gap-2 border-b border-black/5 bg-neutral-50 px-4 py-3">
          <StateBadge state={review.state} />
          <VerdictBadge verdict={review.verdict} />
          <span className="font-semibold text-neutral-900">{review.summary}</span>
          <span className="text-xs text-neutral-400">
            requested by {review.requester} {relativeTime(review.createdAt)} ·{' '}
            <code>{review.reviewRef.replace('refs/heads/', '')}</code> →{' '}
            <code>{review.targetRef.replace('refs/heads/', '')}</code>
          </span>
        </div>
        {review.description.includes('\n') && (
          <div className="border-b border-black/5 px-4 py-3 text-sm">
            <Markdown>{review.description.split('\n').slice(1).join('\n').trim()}</Markdown>
          </div>
        )}
        {(review.comments ?? []).map((comment, i) => (
          <div
            key={`${comment.createdAt}-${i}`}
            className="border-b border-black/5 px-4 py-3 last:border-0"
            style={{ marginLeft: `${comment.depth * 1.5}rem` }}
          >
            <div className="flex flex-wrap items-center gap-2 text-xs text-neutral-500">
              <span className="font-medium text-neutral-700">{comment.author}</span>
              <span>{relativeTime(comment.createdAt)}</span>
              {comment.location && (
                <code className="rounded bg-neutral-100 px-1.5 py-0.5">{comment.location}</code>
              )}
              {comment.resolved === true && <span className="text-green-700">✓ resolved</span>}
              {comment.resolved === false && <span className="text-red-700">✗ needs work</span>}
            </div>
            <div className="mt-1 text-sm">
              <Markdown>{comment.body}</Markdown>
            </div>
          </div>
        ))}
      </div>

      <div className="flex flex-wrap items-center gap-2 rounded-xl border border-dashed border-black/10 px-4 py-3 text-xs text-neutral-500">
        <span>Review from your terminal:</span>
        <code className="rounded bg-neutral-100 px-2 py-1 text-neutral-600">{commentCmd}</code>
        <CopyButton value={commentCmd} />
        <span>
          then push <code>refs/notes/devtools/*</code>.
        </span>
      </div>
    </div>
  )
}

// CompareReviews surfaces reviews that request exactly the comparison being
// viewed (review ref → target ref), linking each to its full thread on the
// reviewed commit.
export function CompareReviews({ repo, from, to }: { repo: string; from: string; to: string }) {
  const query = useReviews(repo, 'all')
  const short = (ref: string) => ref.replace('refs/heads/', '')
  const matches = (query.data?.reviews ?? []).filter(
    (review) => short(review.reviewRef) === to && short(review.targetRef) === from,
  )
  if (matches.length === 0) return null

  return (
    <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
      {matches.map((review) => (
        <Link
          key={review.revision}
          to={`/r/${repo}?${new URLSearchParams({ tab: 'commits', sha: review.revision }).toString()}`}
          className="flex flex-wrap items-center justify-between gap-3 border-b border-black/5 px-4 py-3 last:border-0 hover:bg-neutral-50"
        >
          <span className="flex flex-wrap items-center gap-2">
            <StateBadge state={review.state} />
            <VerdictBadge verdict={review.verdict} />
            <span className="font-medium text-neutral-800">{review.summary}</span>
          </span>
          <span className="text-xs text-neutral-400">
            {review.requester} · {review.commentCount} comment
            {review.commentCount === 1 ? '' : 's'} ·{' '}
            <code className="rounded bg-neutral-100 px-1.5 py-0.5">{review.shortRevision}</code>
          </span>
        </Link>
      ))}
    </div>
  )
}
