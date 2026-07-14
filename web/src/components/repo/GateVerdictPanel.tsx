import type { GateVerdict } from '../../lib/schemas'
import { cx, relativeTime } from '../ui'
import { RawPayload } from './RawPayload'

// SeatGlyph renders one quorum seat's verdict: ✓ approve, ✗ reject, — no
// verdict (the seat responded but didn't vote, or didn't respond).
function seatGlyph(approve: boolean | null): { glyph: string; className: string } {
  if (approve === true) return { glyph: '✓', className: 'text-emerald-600' }
  if (approve === false) return { glyph: '✗', className: 'text-red-600' }
  return { glyph: '—', className: 'text-neutral-400' }
}

// firstSentence splits a seat's reasoning into a lead (shown inline) and the
// remainder (revealed on expand), so long verdicts don't dump walls of text.
// The split is the first sentence terminator followed by whitespace; a reason
// that is a single sentence (or has no terminator) has an empty remainder and
// stays inline.
function firstSentence(s: string): { head: string; rest: string } {
  const trimmed = s.trim()
  const m = trimmed.match(/^([\s\S]*?[.!?])\s+([\s\S]*\S)$/)
  if (m && m[1].length <= 200) return { head: m[1], rest: m[2] }
  return { head: trimmed, rest: '' }
}

// GateVerdictPanel renders a forge pipeline gate verdict as the robot-reviewer
// counterpart of a human code review: the quorum outcome plus every seat's
// individual verdict, durable in the repo as a git note. Renders nothing when
// there is no verdict — safe to embed on every commit page. `hideGoal` drops the
// restated-goal row where the surrounding view already shows it (the epic
// timeline header), so it isn't printed twice.
export default function GateVerdictPanel({
  gate,
  hideGoal = false,
}: {
  gate?: GateVerdict | null
  hideGoal?: boolean
}) {
  if (!gate) return null

  // Unknown schema version: show the raw payload rather than a broken panel.
  if (gate.schema !== 1) {
    return (
      <RawPayload
        label="🤖 pipeline gate"
        note={`unrecognized schema v${gate.schema}`}
        raw={gate.raw}
      />
    )
  }

  const approved = gate.approved
  const seats = gate.seats ?? []
  const blockers = gate.blockers ?? []

  return (
    <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
      <div className="flex flex-wrap items-center gap-2 border-b border-black/5 bg-neutral-50 px-4 py-3">
        <span
          className={cx(
            'inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium ring-1 ring-inset',
            approved
              ? 'bg-emerald-50 text-emerald-700 ring-emerald-200'
              : 'bg-red-50 text-red-700 ring-red-200',
          )}
        >
          <span aria-hidden>🤖</span>
          {approved ? 'gate approved' : 'gate blocked'}
        </span>
        <span className="font-semibold text-neutral-900">
          {gate.approvals}/{gate.attempted} seats approved
        </span>
        {gate.strategy && (
          <code className="rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-500">
            {gate.strategy}
          </code>
        )}
        {gate.timestamp && (
          <span className="ml-auto text-xs text-neutral-400">{relativeTime(gate.timestamp)}</span>
        )}
      </div>

      {gate.restatedGoal && !hideGoal && (
        <div className="border-b border-black/5 px-4 py-3 text-sm text-neutral-700">
          <span className="text-xs font-medium text-neutral-400">GOAL </span>
          {gate.restatedGoal}
        </div>
      )}

      {gate.reason && (
        <div className="border-b border-black/5 px-4 py-2 text-sm text-neutral-600">
          {gate.reason}
        </div>
      )}

      {seats.length > 0 && (
        <div>
          {seats.map((s, i) => {
            const g = seatGlyph(s.approve)
            const { head, rest } = firstSentence(s.reason ?? '')
            const lead = (
              <>
                <span className={cx('font-bold', g.className)}>{g.glyph}</span>
                <span className="font-medium text-neutral-800">{s.provider}</span>
                {head && <span className="text-neutral-500">— {head}</span>}
              </>
            )
            return (
              <div
                key={`${s.provider}-${i}`}
                className="border-b border-black/5 px-4 py-2 text-sm last:border-0"
              >
                {rest ? (
                  <details className="group">
                    <summary className="flex cursor-pointer flex-wrap items-baseline gap-2 marker:content-none">
                      {lead}
                      <span className="ml-1 text-xs text-neutral-400 group-open:hidden">
                        more ▾
                      </span>
                    </summary>
                    <p className="mt-1 ml-6 whitespace-pre-wrap text-neutral-500">{s.reason}</p>
                  </details>
                ) : (
                  <div className="flex flex-wrap items-baseline gap-2">{lead}</div>
                )}
              </div>
            )
          })}
        </div>
      )}

      {blockers.length > 0 && (
        <div className="border-t border-black/5 bg-red-50 px-4 py-3">
          <div className="text-xs font-medium text-red-700">Blockers</div>
          <ul className="mt-1 list-inside list-disc text-sm text-red-700">
            {blockers.map((b, i) => (
              <li key={i}>{b}</li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}
