import { useEpicTimeline } from '../../lib/queries'
import type { JournalEvent, Provenance, WaveStats } from '../../lib/schemas'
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

// reviewSummary pulls the confirmed/canonical counts out of a review gate's
// free-text `details` ("N confirmed of M canonical (…)"), so the log can say
// what the review MEANT (findings that spawn a fixup) rather than the
// contradictory-sounding "review passed". null when the shape isn't recognized.
function reviewSummary(details: string): { confirmed: number; canonical: number } | null {
  const m = details.match(/(\d+)\s+confirmed of\s+(\d+)\s+canonical/)
  if (!m) return null
  return { confirmed: Number(m[1]), canonical: Number(m[2]) }
}

// onOpenCommit navigates the surrounding repo view to a commit; when absent
// (e.g. rendered outside RepoView) shas stay non-interactive code chips.
type Ctx = { provenance: Record<string, Provenance>; onOpenCommit?: (sha: string) => void }

// CommitLink renders a short sha, clickable through to the commit/diff view when
// a navigation handler is wired — tying the pipeline log back to the code.
function CommitLink({ sha, onOpenCommit }: { sha: string; onOpenCommit?: (sha: string) => void }) {
  const short = sha.length > 10 ? sha.slice(0, 10) : sha
  const base = 'rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-500'
  if (!onOpenCommit) return <code className={base}>{short}</code>
  return (
    <button
      type="button"
      onClick={() => onOpenCommit(sha)}
      className={cx(base, 'font-mono hover:bg-neutral-200 hover:text-raspberry')}
      title={`view commit ${short}`}
    >
      {short}
    </button>
  )
}

function ProvField({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex gap-2">
      <dt className="w-24 shrink-0 text-neutral-400">{label}</dt>
      <dd className="min-w-0 break-words text-neutral-600">{children}</dd>
    </div>
  )
}

// LeafProvenanceLine surfaces how a landed leaf was produced — model tier,
// duration, changed-file count inline, with the fuller record (task type, spec
// hash, file list) on expand. Renders nothing for an unrecognized schema.
function LeafProvenanceLine({ p }: { p: Provenance }) {
  if (p.schema !== 1) return null
  const dur = p.durationS ? `${p.durationS.toFixed(1)}s` : undefined
  const files = p.changedFiles ?? []
  const bits = [
    p.modelTier,
    dur,
    files.length ? `${files.length} file${files.length === 1 ? '' : 's'}` : undefined,
  ].filter((b): b is string => Boolean(b))
  if (bits.length === 0) return null

  const summary = (
    <span className="text-xs text-neutral-400">
      {bits.map((b, i) => (
        <span key={i}>
          {i > 0 && ' · '}
          {b}
        </span>
      ))}
    </span>
  )

  const hasMore = files.length > 0 || p.specSha256 || p.taskType || p.complexity || p.requiresTests
  if (!hasMore) return <div className="mt-0.5 ml-6">{summary}</div>

  return (
    <details className="group mt-0.5 ml-6">
      <summary className="cursor-pointer list-none marker:content-none">
        {summary}
        <span className="ml-2 text-xs text-blueberry group-open:hidden">details ▾</span>
      </summary>
      <dl className="mt-1 space-y-0.5 text-xs">
        {p.taskType && <ProvField label="type">{p.taskType}</ProvField>}
        {p.complexity && <ProvField label="complexity">{p.complexity}</ProvField>}
        {p.requiresTests && <ProvField label="tests">{p.requiresTests}</ProvField>}
        {p.specSha256 && (
          <ProvField label="spec">
            <code className="rounded bg-neutral-100 px-1 py-0.5 break-all text-neutral-600">
              {p.specSha256}
            </code>
          </ProvField>
        )}
        {files.length > 0 && (
          <ProvField label="files">
            <ul className="space-y-0.5 font-mono text-neutral-600">
              {files.map((f) => (
                <li key={f}>{f}</li>
              ))}
            </ul>
          </ProvField>
        )}
      </dl>
    </details>
  )
}

type Row = {
  glyph: string
  glyphClass: string
  title: React.ReactNode
  detail?: React.ReactNode
  block?: string // multi-line preformatted body (e.g. gate output)
  body?: React.ReactNode // rich body (e.g. leaf provenance)
}

function describe(ev: JournalEvent, ctx: Ctx): Row {
  const kind = str(ev, 'event')
  switch (kind) {
    case 'leaf_dispatch': {
      const status = str(ev, 'status')
      const leaf = str(ev, 'leaf')
      // Provenance is joined by leaf title (the journal's commit_id may be a jj
      // change id, not a git sha). When a note is found it carries the real git
      // commit — link that; otherwise fall back to the raw id as plain text,
      // since we can't assume it resolves as a git object.
      const prov = leaf ? ctx.provenance[leaf] : undefined
      const linkSha = prov?.commit ?? ''
      const rawCommit = str(ev, 'commit_id')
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
            <span className="font-medium text-neutral-800">{leaf}</span>{' '}
            <span className="text-neutral-500">{status}</span>
          </>
        ),
        detail: (
          <>
            {str(ev, 'reason') && <span className="text-neutral-500">{str(ev, 'reason')}</span>}
            {linkSha ? (
              <span className="ml-2">
                <CommitLink sha={linkSha} onOpenCommit={ctx.onOpenCommit} />
              </span>
            ) : (
              rawCommit && (
                <code className="ml-2 rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-500">
                  {rawCommit.length > 12 ? rawCommit.slice(0, 12) : rawCommit}
                </code>
              )
            )}
          </>
        ),
        body: prov ? <LeafProvenanceLine p={prov} /> : undefined,
      }
    }
    case 'gate_result': {
      const gate = str(ev, 'gate')
      const passed = bool(ev, 'passed')
      const details = str(ev, 'details') ? stripAnsi(str(ev, 'details')) : ''
      // The review gate is advisory — it never blocks, and confirmed findings
      // feed the next replan as fix-ups. "passed" reads as a contradiction, so
      // frame it by outcome instead.
      if (gate === 'review') {
        const rs = details ? reviewSummary(details) : null
        const n = rs?.confirmed ?? 0
        if (n > 0) {
          return {
            glyph: '⚑',
            glyphClass: 'text-amber-500',
            title: (
              <>
                <span className="text-neutral-500">review</span>{' '}
                <span className="font-medium text-neutral-800">
                  {n} finding{n === 1 ? '' : 's'} → fixup
                </span>
              </>
            ),
            detail: details && <span className="text-neutral-500">{details}</span>,
          }
        }
        return {
          glyph: '✓',
          glyphClass: 'text-emerald-600',
          title: (
            <>
              <span className="text-neutral-500">review</span>{' '}
              <span className="text-neutral-500">clean — no findings</span>
            </>
          ),
          detail: details && <span className="text-neutral-500">{details}</span>,
        }
      }
      return {
        glyph: passed ? '✓' : '✗',
        glyphClass: passed ? 'text-emerald-600' : 'text-red-600',
        title: (
          <>
            <span className="text-neutral-500">gate</span>{' '}
            <span className="font-medium text-neutral-800">{gate}</span>{' '}
            <span className="text-neutral-500">{passed ? 'passed' : 'failed'}</span>
          </>
        ),
        block: details || undefined,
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

function JournalRow({ ev, ctx }: { ev: JournalEvent; ctx: Ctx }) {
  const { glyph, glyphClass, title, detail, block, body } = describe(ev, ctx)
  return (
    <div className="px-4 py-2 text-sm">
      <div className="flex items-baseline gap-3">
        <span className={cx('font-bold', glyphClass)}>{glyph}</span>
        <span className="min-w-0 break-words">
          {title}
          {detail && <span className="ml-1">{detail}</span>}
        </span>
      </div>
      {body}
      {block && (
        <pre className="mt-1 ml-6 max-h-64 overflow-auto rounded bg-neutral-50 px-3 py-2 font-mono text-xs whitespace-pre-wrap text-neutral-500">
          {block}
        </pre>
      )}
    </div>
  )
}

// WaveStatsBadges shows a wave's own outcome tally (from its wave-NNNN.json).
// Landed is always shown; failed/findings only when non-zero, to keep clean
// waves quiet.
function WaveStatsBadges({ r }: { r: WaveStats }) {
  return (
    <span className="flex items-center gap-2 text-xs">
      <span className="text-emerald-600">{r.landed} landed</span>
      {r.failed > 0 && <span className="text-red-600">{r.failed} failed</span>}
      {r.findings > 0 && (
        <span className="text-amber-600">
          {r.findings} finding{r.findings === 1 ? '' : 's'}
        </span>
      )}
    </span>
  )
}

// GoalRescope shows the architect's restated goal as the headline, revealing the
// human's original ask on expand — making the human-in-the-loop re-scoping the
// gate reviewer needs to see visible rather than silently swallowed.
function GoalRescope({ asStated, restated }: { asStated: string; restated?: string }) {
  return (
    <details className="group mt-3">
      <summary className="cursor-pointer list-none marker:content-none">
        {restated && <span className="text-sm text-neutral-700">{restated}</span>}
        <span className="ml-2 text-xs whitespace-nowrap text-blueberry">
          <span className="group-open:hidden">↳ re-scoped from original ask ▾</span>
          <span className="hidden group-open:inline">hide original ask ▴</span>
        </span>
      </summary>
      <div className="mt-2 border-l-2 border-amber-300 pl-3 text-sm">
        <div className="text-xs font-medium text-neutral-400">HUMAN ASKED</div>
        <div className="mt-0.5 text-neutral-500">{asStated}</div>
      </div>
    </details>
  )
}

export default function EpicTimeline({
  repo,
  slug,
  onBack,
  onOpenCommit,
}: {
  repo: string
  slug: string
  onBack: () => void
  onOpenCommit?: (sha: string) => void
}) {
  const query = useEpicTimeline(repo, slug)
  const data = query.data
  const ctx: Ctx = { provenance: data?.provenance ?? {}, onOpenCommit }
  // The chain's first commit is the framing, not a wave — exclude it from the count.
  const waveCount = data ? data.waves.filter((w) => w.kind !== 'framing').length : 0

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

      {data && (
        <>
          <div className="rounded-xl border border-black/5 bg-white p-5">
            <div className="flex flex-wrap items-center gap-2">
              <code className="rounded bg-neutral-100 px-2 py-0.5 text-sm font-medium text-neutral-700">
                {data.slug}
              </code>
              {data.approved != null && (
                <span
                  className={cx(
                    'rounded-full px-2 py-0.5 text-xs font-medium ring-1 ring-inset',
                    data.approved
                      ? 'bg-emerald-50 text-emerald-700 ring-emerald-200'
                      : 'bg-neutral-100 text-neutral-500 ring-neutral-200',
                  )}
                >
                  {data.approved ? 'framing approved' : 'framing pending'}
                </span>
              )}
              {data.rescoped && (
                <span className="rounded-full bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-700 ring-1 ring-inset ring-amber-200">
                  rescoped
                </span>
              )}
              <span className="text-xs text-neutral-400">
                {waveCount} wave{waveCount === 1 ? '' : 's'}
              </span>
            </div>
            {data.rescoped && data.goalAsStated ? (
              <GoalRescope asStated={data.goalAsStated} restated={data.restatedGoal} />
            ) : (
              data.restatedGoal && (
                <p className="mt-3 text-sm text-neutral-700">{data.restatedGoal}</p>
              )
            )}
          </div>

          <GateVerdictPanel gate={data.gate} hideGoal />

          {data.journal.length > 0 && (
            <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
              <div className="border-b border-black/5 bg-neutral-50 px-4 py-2 text-xs font-medium text-neutral-500">
                Decision log
              </div>
              <div className="divide-y divide-black/5">
                {data.journal.map((ev, i) => (
                  <JournalRow key={i} ev={ev} ctx={ctx} />
                ))}
              </div>
            </div>
          )}

          {data.waves.length > 0 && (
            <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
              <div className="border-b border-black/5 bg-neutral-50 px-4 py-2 text-xs font-medium text-neutral-500">
                Waves
              </div>
              {data.waves.map((wave) => (
                <div
                  key={wave.sha}
                  className="flex flex-wrap items-center gap-2 border-b border-black/5 px-4 py-2 text-sm last:border-0"
                >
                  <span className="font-medium text-neutral-800">{wave.message}</span>
                  {wave.report && <WaveStatsBadges r={wave.report} />}
                  <span className="ml-auto flex items-center gap-3 text-xs text-neutral-400">
                    {relativeTime(wave.when)}
                    <CommitLink sha={wave.sha} onOpenCommit={onOpenCommit} />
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
