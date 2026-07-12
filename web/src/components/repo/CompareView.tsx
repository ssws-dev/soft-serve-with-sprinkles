import { Link } from 'react-router-dom'
import { useCompare, useRefs } from '../../lib/queries'
import { CopyButton, cx, Empty, ErrorState, relativeTime, Spinner } from '../ui'
import DiffView from '../DiffView'
import RefSelect from './RefSelect'
import { CompareReviews } from './ReviewThread'

// CompareView diffs two refs — the read half of a PR. The comparison is
// GitHub-style: commits unique to `to`, diffed against the merge base.
// MergeCommand offers the terminal path for "merge `to` into `from`" — the
// deliberate substitute for a merge button: nothing happens server-side, and
// the pre-receive CI gate (ci.md § Branch protection) checks the pushed
// result. Rendered only when both sides are named branches.
function MergeCommand({ repo, from, to }: { repo: string; from: string; to: string }) {
  const refs = useRefs(repo)
  const isBranch = (name: string) => (refs.data?.branches ?? []).some((b) => b.name === name)
  if (!isBranch(from) || !isBranch(to) || from === to) return null
  const cmd = `git fetch origin && git checkout ${from} && git merge --no-ff origin/${to} && git push`

  return (
    <div className="flex flex-wrap items-center gap-2 rounded-xl border border-dashed border-black/10 px-4 py-3 text-xs text-neutral-500">
      <span>Merge on your machine:</span>
      <code className="rounded bg-neutral-100 px-2 py-1 text-neutral-600">{cmd}</code>
      <CopyButton value={cmd} />
    </div>
  )
}

export default function CompareView({
  repo,
  from,
  to,
  onChange,
}: {
  repo: string
  from: string
  to: string
  onChange: (from: string, to: string) => void
}) {
  const cmp = useCompare(repo, from, to)

  const commitLink = (sha: string) =>
    `/r/${repo}?${new URLSearchParams({ tab: 'commits', sha }).toString()}`

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2 text-sm text-neutral-500">
        <span>base</span>
        <RefSelect repo={repo} refName={from} onChange={(ref) => onChange(ref, to)} />
        <button
          type="button"
          onClick={() => onChange(to, from)}
          title="Swap base and compare"
          className="rounded-lg px-2 py-1.5 text-neutral-500 ring-1 ring-black/10 transition hover:bg-neutral-50"
        >
          ⇄
        </button>
        <span>compare</span>
        <RefSelect repo={repo} refName={to} onChange={(ref) => onChange(from, ref)} />
      </div>

      {cmp.isLoading && <Spinner />}
      {cmp.error && <ErrorState message={(cmp.error as Error).message} />}

      {cmp.data && (
        <>
          <div className="rounded-xl border border-black/5 bg-white px-4 py-3 text-sm text-neutral-600">
            <span className="font-mono text-neutral-800">{cmp.data.to.ref}</span> is{' '}
            <span className="font-semibold">{cmp.data.totalCommits}</span> commit
            {cmp.data.totalCommits === 1 ? '' : 's'} ahead of{' '}
            <span className="font-mono text-neutral-800">{cmp.data.from.ref}</span>
            {cmp.data.stats.files > 0 && (
              <>
                {' · '}
                <span className="text-green-700">+{cmp.data.stats.additions}</span>{' '}
                <span className="text-red-700">−{cmp.data.stats.deletions}</span> in{' '}
                {cmp.data.stats.files} file{cmp.data.stats.files === 1 ? '' : 's'}
              </>
            )}
          </div>

          <CompareReviews repo={repo} from={from} to={to} />

          {cmp.data.totalCommits > 0 && <MergeCommand repo={repo} from={from} to={to} />}

          {cmp.data.totalCommits === 0 && cmp.data.files.length === 0 && (
            <Empty>
              These refs are identical, or the base already contains everything on the compare side.
            </Empty>
          )}

          {cmp.data.truncatedCommits && (
            <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-2 text-sm text-amber-800">
              Showing the newest {cmp.data.commits.length} of {cmp.data.totalCommits} commits.
            </div>
          )}

          {cmp.data.commits.length > 0 && (
            <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
              {cmp.data.commits.map((c) => (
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

          {cmp.data.truncated && (
            <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-2 text-sm text-amber-800">
              This diff is too large to show in full — some files or lines were omitted. Fetch the
              refs locally for the complete picture.
            </div>
          )}

          {cmp.data.files.length > 0 && (
            <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
              <table className="w-full text-sm">
                <tbody>
                  {cmp.data.files.map((f) => (
                    <tr key={f.name} className="border-b border-black/5 last:border-0">
                      <td className="px-4 py-2">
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
                        <span className="font-mono text-neutral-700">{f.name}</span>
                      </td>
                      <td className="px-4 py-2 text-right font-mono text-xs">
                        <span className="text-green-700">+{f.additions}</span>{' '}
                        <span className="text-red-700">−{f.deletions}</span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          {cmp.data.patch.trim() && <DiffView patch={cmp.data.patch} />}
        </>
      )}
    </div>
  )
}
