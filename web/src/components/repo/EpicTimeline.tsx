import { useEpicTimeline } from '../../lib/queries'
import type { JournalEvent } from '../../lib/schemas'
import { cx, ErrorState, relativeTime, Spinner } from '../ui'
import GateVerdictPanel from './GateVerdictPanel'

// --- journal event rendering -------------------------------------------------
// Events are heterogeneous, versionless records; read fields defensively and
// fall back to raw JSON for an unknown `event` kind so the log never breaks.

function str(ev: JournalEvent, key: string): string {
  const v = ev[key]
  return typeof v === 'string' ? v : ''
}

function bool(ev: JournalEvent, key: string): boolean | undefined {
  const v = ev[key]
  return typeof v === 'boolean' ? v : undefined
}

type EventStyle = { glyph: string; className: string }

function dispatchStyle(status: string): EventStyle {
  switch (status) {
    case 'done':
      return { glyph: '✓', className: 'text-emerald-600' }
    case 'failed':
      return { glyph: '✗', className: 'text-red-600' }
    default:
      return { glyph: '•', className: 'text-neutral-400' }
  }
}

function JournalRow({ ev }: { ev: JournalEvent }) {
  const kind = str(ev, 'event')

  let glyph = '•'
  let glyphClass = 'text-neutral-300'
  let title: React.ReactNode = kind || 'event'
  let detail: React.ReactNode = null

  switch (kind) {
    case 'leaf_dispatch': {
      const status = str(ev, 'status')
      const s = dispatchStyle(status)
      glyph = s.glyph
      glyphClass = s.className
      const commit = str(ev, 'commit_id')
      title = (
        <>
          <span className="font-medium text-neutral-800">{str(ev, 'leaf')}</span>{' '}
          <span className="text-neutral-500">{status}</span>
        </>
      )
      detail = (
        <>
          {str(ev, 'reason') && <span className="text-neutral-500">{str(ev, 'reason')}</span>}
          {commit && (
            <code className="ml-2 rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-500">
              {commit.slice(0, 10)}
            </code>
          )}
        </>
      )
      break
    }
    case 'gate_result': {
      const passed = bool(ev, 'passed')
      glyph = passed ? '✓' : '✗'
      glyphClass = passed ? 'text-emerald-600' : 'text-red-600'
      title = (
        <>
          <span className="text-neutral-500">gate</span>{' '}
          <span className="font-medium text-neutral-800">{str(ev, 'gate')}</span>{' '}
          <span className="text-neutral-500">{passed ? 'passed' : 'failed'}</span>
        </>
      )
      detail = str(ev, 'details') && <span className="text-neutral-500">{str(ev, 'details')}</span>
      break
    }
    case 'replan': {
      glyph = '↻'
      glyphClass = 'text-blueberry'
      title = (
        <>
          <span className="text-neutral-500">replan</span>{' '}
          <span className="font-medium text-neutral-800">{str(ev, 'action')}</span>
          {str(ev, 'leaf') && <span className="ml-1 text-neutral-500">{str(ev, 'leaf')}</span>}
        </>
      )
      break
    }
    case 'escalation': {
      glyph = '⚠'
      glyphClass = 'text-amber-500'
      title = (
        <>
          <span className="text-neutral-500">escalation</span>{' '}
          <span className="font-medium text-neutral-800">{str(ev, 'leaf')}</span>
        </>
      )
      detail = str(ev, 'reason') && <span className="text-neutral-500">{str(ev, 'reason')}</span>
      break
    }
    case 'leaf_context': {
      glyph = '·'
      glyphClass = 'text-neutral-300'
      title = (
        <span className="text-neutral-500">
          context for <span className="text-neutral-700">{str(ev, 'leaf')}</span>
        </span>
      )
      break
    }
    default: {
      // Unknown event kind (or a malformed {raw} record) — show it verbatim.
      return (
        <div className="flex gap-3 px-4 py-2">
          <span className="text-neutral-300">?</span>
          <pre className="overflow-x-auto font-mono text-xs text-neutral-500">
            {JSON.stringify(ev, null, 0)}
          </pre>
        </div>
      )
    }
  }

  return (
    <div className="flex items-baseline gap-3 px-4 py-2 text-sm">
      <span className={cx('font-bold', glyphClass)}>{glyph}</span>
      <span className="min-w-0 break-words">
        {title}
        {detail && <span className="ml-1">{detail}</span>}
      </span>
    </div>
  )
}

export default function EpicTimeline({
  repo,
  slug,
  onBack,
}: {
  repo: string
  slug: string
  onBack: () => void
}) {
  const query = useEpicTimeline(repo, slug)

  return (
    <div className="space-y-4">
      <button
        type="button"
        onClick={onBack}
        className="inline-block text-sm text-neutral-500 hover:text-raspberry"
      >
        ← all epics
      </button>

      {query.isLoading && <Spinner />}
      {query.error && <ErrorState message={(query.error as Error).message} />}

      {query.data && (
        <>
          <div className="rounded-xl border border-black/5 bg-white p-5">
            <div className="flex flex-wrap items-center gap-2">
              <code className="rounded bg-neutral-100 px-2 py-0.5 text-sm font-medium text-neutral-700">
                {query.data.slug}
              </code>
              {query.data.approved != null && (
                <span
                  className={cx(
                    'rounded-full px-2 py-0.5 text-xs font-medium ring-1 ring-inset',
                    query.data.approved
                      ? 'bg-emerald-50 text-emerald-700 ring-emerald-200'
                      : 'bg-neutral-100 text-neutral-500 ring-neutral-200',
                  )}
                >
                  {query.data.approved ? 'framing approved' : 'framing pending'}
                </span>
              )}
              <span className="text-xs text-neutral-400">
                {query.data.waves.length} wave{query.data.waves.length === 1 ? '' : 's'}
              </span>
            </div>
            {query.data.restatedGoal && (
              <p className="mt-3 text-sm text-neutral-700">{query.data.restatedGoal}</p>
            )}
          </div>

          <GateVerdictPanel gate={query.data.gate} />

          {query.data.journal.length > 0 && (
            <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
              <div className="border-b border-black/5 bg-neutral-50 px-4 py-2 text-xs font-medium text-neutral-500">
                Decision log
              </div>
              <div className="divide-y divide-black/5">
                {query.data.journal.map((ev, i) => (
                  <JournalRow key={i} ev={ev} />
                ))}
              </div>
            </div>
          )}

          {query.data.waves.length > 0 && (
            <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
              <div className="border-b border-black/5 bg-neutral-50 px-4 py-2 text-xs font-medium text-neutral-500">
                Waves
              </div>
              {query.data.waves.map((wave) => (
                <div
                  key={wave.sha}
                  className="flex flex-wrap items-center gap-2 border-b border-black/5 px-4 py-2 text-sm last:border-0"
                >
                  <span className="font-medium text-neutral-800">{wave.message}</span>
                  <span className="ml-auto flex items-center gap-3 text-xs text-neutral-400">
                    {relativeTime(wave.when)}
                    <code className="rounded bg-neutral-100 px-1.5 py-0.5 text-neutral-500">
                      {wave.shortSha}
                    </code>
                  </span>
                </div>
              ))}
            </div>
          )}
        </>
      )}
    </div>
  )
}
