import { useNavigate } from 'react-router-dom'
import { useCommit } from '../../lib/queries'
import { useListNav } from '../../lib/useKeyboardNav'
import { cx, ErrorState, relativeTime, SignaturePill, Spinner } from '../ui'
import { ChangeId } from './ChangeId'
import KeyboardHelp from '../KeyboardHelp'
import DiffView from '../DiffView'
import { StatusList } from './CommitStatus'
import ReviewThread from './ReviewThread'
import GateVerdictPanel from './GateVerdictPanel'
import ProvenanceBadge from './ProvenanceBadge'

const HELP: [string, string][] = [
  ['h / ←', 'back to commits'],
  ['? / esc', 'help / close'],
]

export default function CommitView({
  repo,
  refName,
  sha,
}: {
  repo: string
  refName: string
  sha: string
}) {
  const navigate = useNavigate()
  const c = useCommit(repo, sha)

  const { help, setHelp } = useListNav({
    count: 0,
    onParent: () =>
      navigate(`/r/${repo}?${new URLSearchParams({ ref: refName, tab: 'commits' }).toString()}`),
  })

  return (
    <div className="space-y-4">
      {c.isLoading && <Spinner />}
      {c.error && <ErrorState message={(c.error as Error).message} />}

      {c.data && (
        <>
          <div className="rounded-xl border border-black/5 bg-white p-5">
            <h2 className="font-semibold text-neutral-900">{c.data.commit.summary}</h2>
            {c.data.commit.message.split('\n').slice(1).join('\n').trim() && (
              <pre className="mt-2 whitespace-pre-wrap font-sans text-sm text-neutral-600">
                {c.data.commit.message.split('\n').slice(1).join('\n').trim()}
              </pre>
            )}
            <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-neutral-400">
              <span>
                {c.data.commit.author.name} &lt;{c.data.commit.author.email}&gt;
              </span>
              <span>·</span>
              <span>{relativeTime(c.data.commit.when)}</span>
              <span>·</span>
              <code className="rounded bg-neutral-100 px-1.5 py-0.5 text-neutral-500">
                {c.data.commit.sha.slice(0, 10)}
              </code>
              <ChangeId id={c.data.commit.changeId} />
              <SignaturePill sig={c.data.commit.signature} />
              <span>·</span>
              <span className="text-green-700">+{c.data.stats.additions}</span>
              <span className="text-red-700">−{c.data.stats.deletions}</span>
              <span>
                in {c.data.stats.files} file{c.data.stats.files === 1 ? '' : 's'}
              </span>
            </div>
          </div>

          <StatusList repo={repo} sha={sha} />

          <ProvenanceBadge provenance={c.data.provenance} />

          <GateVerdictPanel gate={c.data.gate} />

          <ReviewThread repo={repo} revision={sha} />

          {c.data.files.length > 0 && (
            <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
              <table className="w-full text-sm">
                <tbody>
                  {c.data.files.map((f) => (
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

          {c.data.patch.trim() && <DiffView patch={c.data.patch} />}
        </>
      )}

      {help && <KeyboardHelp rows={HELP} onClose={() => setHelp(false)} />}
    </div>
  )
}
