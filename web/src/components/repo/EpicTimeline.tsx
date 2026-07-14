import { useEpicTimeline } from '../../lib/queries'
import type { JournalEvent } from '../../lib/schemas'
import { cx, ErrorState, relativeTime, Spinner } from '../ui'
import GateVerdictPanel from './GateVerdictPanel'

// --- journal event rendering -------------------------------------------------
// Events are heterogeneous, versionless records; read fields defensively and
// fall back to a humanized view for an unknown `event` kind so the log never
// breaks. The known kinds mirror forge's journal producers.

function str(ev: JournalEvent, key: string): string {
  const v = ev[key]
  return typeof v === 'string' ? v : ''
}

function bool(ev: JournalEvent, key: string): boolean | undefined {
  const v = ev[key]
  return typeof v === 'boolean' ? v : undefined
}

function num(ev: JournalEvent, key: string): number | undefined {
  const v = ev[key]
  return typeof v === 'number' ? v : undefined
}

function strList(ev: JournalEvent, key: string): string[] {
  const v = ev[key]
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []
}

// stripAnsi removes SGR color escapes so tool output (e.g. a failed suite log)
// reads as plain text instead of literal `\x1b[36m…` noise.
function stripAnsi(s: string): string {
  // eslint-disable-next-line no-control-regex
  return s.replace(/\x1b\[[0-9;]*m/g, '')
}

function humanize(kind: string): string {
  return kind ? kind.replace(/_/g, ' ') : 'event'
}

type Row = {
  glyph: string
  glyphClass: string
  title: React.ReactNode
  detail?: React.ReactNode
  block?: string // multi-line preformatted body (e.g. gate output)
}

function describe(ev: JournalEvent): Row {
  const kind = str(ev, 'event')
  switch (kind) {
    case 'leaf_dispatch': {
      const status = str(ev, 'status')
      const commit = str(ev, 'commit_id')
      const g =
        status === 'done'
          ? { glyph: '✓', glyphClass: 'text-emerald-600' }
          : status === 'failed'
            ? { glyph: '✗', glyphClass: 'text-red-600' }
            : { glyph: '•', glyphClass: 'text-neutral-400' }
      return {
        ...g,
        title: (
          <>
            <span className="font-medium text-neutral-800">{str(ev, 'leaf')}</span>{' '}
            <span className="text-neutral-500">{status}</span>
          </>
        ),
        detail: (
          <>
            {str(ev, 'reason') && <span className="text-neutral-500">{str(ev, 'reason')}</span>}
            {commit && (
              <code className="ml-2 rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-500">
                {commit.slice(0, 10)}
              </code>
            )}
          </>
        ),
      }
    }
    case 'gate_result': {
      const passed = bool(ev, 'passed')
      return {
        glyph: passed ? '✓' : '✗',
        glyphClass: passed ? 'text-emerald-600' : 'text-red-600',
        title: (
          <>
            <span className="text-neutral-500">gate</span>{' '}
            <span className="font-medium text-neutral-800">{str(ev, 'gate')}</span>{' '}
            <span className="text-neutral-500">{passed ? 'passed' : 'failed'}</span>
          </>
        ),
        block: str(ev, 'details') ? stripAnsi(str(ev, 'details')) : undefined,
      }
    }
    case 'replan':
      return {
        glyph: '↻',
        glyphClass: 'text-blueberry',
        title: (
          <>
            <span className="text-neutral-500">replan</span>{' '}
            <span className="font-medium text-neutral-800">{str(ev, 'action')}</span>
            {str(ev, 'leaf') && <span className="ml-1 text-neutral-500">{str(ev, 'leaf')}</span>}
          </>
        ),
      }
    case 'escalation':
      return {
        glyph: '⚠',
        glyphClass: 'text-amber-500',
        title: (
          <>
            <span className="text-neutral-500">escalation</span>{' '}
            <span className="font-medium text-neutral-800">{str(ev, 'leaf')}</span>
          </>
        ),
        detail: str(ev, 'reason') && <span className="text-neutral-500">{str(ev, 'reason')}</span>,
      }
    case 'leaf_context':
      return {
        glyph: '·',
        glyphClass: 'text-neutral-300',
        title: (
          <span className="text-neutral-500">
            context for <span className="text-neutral-700">{str(ev, 'leaf')}</span>
          </span>
        ),
      }
    case 'emit_task':
      return {
        glyph: '+',
        glyphClass: 'text-neutral-400',
        title: (
          <>
            <span className="text-neutral-500">task {str(ev, 'action') || 'emitted'}</span>{' '}
            <span className="font-medium text-neutral-800">{str(ev, 'title')}</span>
          </>
        ),
      }
    case 'reconcile_demotion':
      return {
        glyph: '↓',
        glyphClass: 'text-neutral-400',
        title: (
          <>
            <span className="text-neutral-500">demoted to serial</span>{' '}
            <span className="font-medium text-neutral-800">{str(ev, 'leaf')}</span>
          </>
        ),
      }
    case 'scheduler_deferred': {
      const leaves = strList(ev, 'leaves')
      return {
        glyph: '⏸',
        glyphClass: 'text-neutral-400',
        title: (
          <span className="text-neutral-500">
            deferred {leaves.length} le
            {leaves.length === 1 ? 'af' : 'aves'}
          </span>
        ),
        detail: leaves.length > 0 && <span className="text-neutral-500">{leaves.join(', ')}</span>,
      }
    }
    case 'lesson_proposed':
      return {
        glyph: '✎',
        glyphClass: 'text-blueberry',
        title: (
          <>
            <span className="text-neutral-500">lesson</span>{' '}
            <span className="font-medium text-neutral-800">{str(ev, 'lesson')}</span>
          </>
        ),
      }
    case 'budget_exhausted': {
      const used = num(ev, 'used_tokens')
      const budget = num(ev, 'budget_tokens')
      const waves = num(ev, 'waves_run')
      return {
        glyph: '■',
        glyphClass: 'text-amber-500',
        title: <span className="font-medium text-neutral-800">budget exhausted — parked</span>,
        detail: (
          <span className="text-neutral-500">
            {used != null &&
              budget != null &&
              `${used.toLocaleString()} / ${budget.toLocaleString()} tokens`}
            {waves != null && ` · ${waves} wave${waves === 1 ? '' : 's'}`}
          </span>
        ),
      }
    }
    default: {
      // Unknown/future event kind, or a malformed {raw} record. Prefer a
      // humanized one-liner over dumping raw JSON; keep the raw string if that
      // is all we have.
      const raw = str(ev, 'raw')
      if (raw) {
        return { glyph: '?', glyphClass: 'text-neutral-300', title: null, block: raw }
      }
      const rest = Object.entries(ev)
        .filter(([k]) => k !== 'event')
        .map(([k, v]) => `${k}: ${typeof v === 'object' ? JSON.stringify(v) : String(v)}`)
        .join(' · ')
      return {
        glyph: '•',
        glyphClass: 'text-neutral-300',
        title: <span className="text-neutral-500">{humanize(kind)}</span>,
        detail: rest && <span className="text-neutral-500">{rest}</span>,
      }
    }
  }
}

function JournalRow({ ev }: { ev: JournalEvent }) {
  const { glyph, glyphClass, title, detail, block } = describe(ev)
  return (
    <div className="px-4 py-2 text-sm">
      <div className="flex items-baseline gap-3">
        <span className={cx('font-bold', glyphClass)}>{glyph}</span>
        <span className="min-w-0 break-words">
          {title}
          {detail && <span className="ml-1">{detail}</span>}
        </span>
      </div>
      {block && (
        <pre className="mt-1 ml-6 max-h-64 overflow-auto rounded bg-neutral-50 px-3 py-2 font-mono text-xs whitespace-pre-wrap text-neutral-500">
          {block}
        </pre>
      )}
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
