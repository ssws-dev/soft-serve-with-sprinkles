import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { useIssues } from '../../lib/queries'
import { useListNav } from '../../lib/useKeyboardNav'
import { Badge, cx, Empty, ErrorState, relativeTime, Spinner } from '../ui'
import KeyboardHelp from '../KeyboardHelp'

const HELP: [string, string][] = [
  ['j / k', 'move down / up'],
  ['enter / l', 'open issue'],
  ['h / ←', 'back to files'],
  ['g g / G', 'first / last'],
  ['? / esc', 'help / close'],
]

type Filter = 'open' | 'closed' | 'all'

// StateDot follows git-bug's own color language: green open, purple closed.
function StateDot({ state }: { state: 'open' | 'closed' }) {
  return (
    <span
      title={state}
      className={cx(
        'mt-1.5 h-2.5 w-2.5 shrink-0 rounded-full',
        state === 'open' ? 'bg-emerald-500' : 'bg-violet-500',
      )}
    />
  )
}

export default function IssuesList({ repo, refName }: { repo: string; refName: string }) {
  const navigate = useNavigate()
  // The filter lives in the URL (?state=) so opening an issue and navigating
  // back — or sharing the link — keeps the selected filter.
  const [sp, setSp] = useSearchParams()
  const rawState = sp.get('state')
  const filter: Filter = rawState === 'closed' || rawState === 'all' ? rawState : 'open'
  const setFilter = (value: Filter) => {
    const next = new URLSearchParams(sp)
    if (value === 'open') next.delete('state')
    else next.set('state', value)
    setSp(next)
  }
  const query = useIssues(repo, filter)
  const issues = query.data?.issues ?? []

  const issueLink = (id: string) => {
    const params = new URLSearchParams({ ref: refName, tab: 'issues', issue: id })
    if (filter !== 'open') params.set('state', filter)
    return `/r/${repo}?${params.toString()}`
  }

  const { index, containerRef, help, setHelp } = useListNav({
    count: issues.length,
    onActivate: (i) => {
      const issue = issues[i]
      if (issue) navigate(issueLink(issue.id))
    },
    onParent: () => navigate(`/r/${repo}?${new URLSearchParams({ ref: refName }).toString()}`),
  })

  const filterButton = (value: Filter, label: string, count?: number) => (
    <button
      type="button"
      onClick={() => setFilter(value)}
      className={cx(
        'rounded-lg px-3 py-1.5 text-sm transition',
        filter === value
          ? 'bg-neutral-900 font-medium text-white'
          : 'text-neutral-600 ring-1 ring-black/10 hover:bg-neutral-50',
      )}
    >
      {label}
      {count !== undefined && <span className="ml-1.5 text-xs opacity-70">{count}</span>}
    </button>
  )

  return (
    <div className="space-y-4">
      {query.isLoading && <Spinner />}
      {query.error && <ErrorState message={(query.error as Error).message} />}

      {query.data && (
        <>
          <div className="flex items-center gap-2">
            {filterButton('open', 'Open', query.data.open)}
            {filterButton('closed', 'Closed', query.data.closed)}
            {filterButton('all', 'All')}
          </div>

          {issues.length === 0 &&
            (query.data.open + query.data.closed === 0 ? (
              <Empty>
                <p>No issues.</p>
                <p className="mt-2">
                  This repo tracks issues with{' '}
                  <a
                    href="https://github.com/git-bug/git-bug"
                    target="_blank"
                    rel="noreferrer"
                    className="text-raspberry hover:underline"
                  >
                    git-bug
                  </a>{' '}
                  — file one locally with{' '}
                  <code className="rounded bg-neutral-100 px-1.5 py-0.5">git bug</code> and push.
                </p>
              </Empty>
            ) : (
              <Empty>No {filter} issues.</Empty>
            ))}

          {issues.length > 0 && (
            <div
              ref={containerRef}
              className="overflow-hidden rounded-xl border border-black/5 bg-white"
            >
              {issues.map((issue, i) => (
                <Link
                  key={issue.id}
                  to={issueLink(issue.id)}
                  data-idx={i}
                  className={cx(
                    'flex items-start justify-between gap-4 border-b border-black/5 px-4 py-3 last:border-0',
                    i === index ? 'bg-raspberry/10' : 'hover:bg-neutral-50',
                  )}
                >
                  <div className="flex min-w-0 items-start gap-3">
                    <StateDot state={issue.state} />
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate font-medium text-neutral-800">{issue.title}</span>
                        {issue.labels.map((label) => (
                          <Badge key={label}>{label}</Badge>
                        ))}
                      </div>
                      <div className="mt-0.5 text-xs text-neutral-400">
                        {issue.shortId} · {issue.author} · updated {relativeTime(issue.lastEdited)}
                      </div>
                    </div>
                  </div>
                  <span className="shrink-0 rounded bg-neutral-100 px-2 py-0.5 text-xs text-neutral-500">
                    💬 {issue.commentCount}
                  </span>
                </Link>
              ))}
            </div>
          )}
        </>
      )}

      {help && <KeyboardHelp rows={HELP} onClose={() => setHelp(false)} />}
    </div>
  )
}
