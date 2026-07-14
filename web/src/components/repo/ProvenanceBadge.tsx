import type { Provenance } from '../../lib/schemas'
import { relativeTime } from '../ui'
import { RawPayload } from './RawPayload'

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  if (children === undefined || children === null || children === '') return null
  return (
    <div className="flex gap-2">
      <dt className="w-32 shrink-0 text-neutral-400">{label}</dt>
      <dd className="min-w-0 break-words text-neutral-700">{children}</dd>
    </div>
  )
}

// ProvenanceBadge renders the forge leaf-provenance note on a machine-written
// commit: a "machine-written" badge and an expandable record of how the commit
// was produced (task, spec hash, model tier, gates, wave). Renders nothing on
// an ordinary human commit — safe to embed on every commit page.
export default function ProvenanceBadge({ provenance }: { provenance?: Provenance | null }) {
  if (!provenance) return null

  if (provenance.schema !== 1) {
    return (
      <RawPayload
        label="🤖 machine-written"
        note={`unrecognized schema v${provenance.schema}`}
        raw={provenance.raw}
      />
    )
  }

  const p = provenance
  const dur = p.durationS ? `${p.durationS.toFixed(1)}s` : undefined

  return (
    <details className="group overflow-hidden rounded-xl border border-black/5 bg-white">
      <summary className="flex cursor-pointer flex-wrap items-center gap-2 px-4 py-3 text-sm marker:content-none">
        <span className="inline-flex items-center gap-1.5 rounded-full bg-blueberry/15 px-2.5 py-0.5 text-xs font-medium text-blueberry ring-1 ring-inset ring-blueberry/30">
          <span aria-hidden>🤖</span> machine-written
        </span>
        {p.leaf && <span className="font-medium text-neutral-800">{p.leaf}</span>}
        {p.modelTier && (
          <code className="rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-500">
            {p.modelTier}
          </code>
        )}
        {typeof p.wave === 'number' && (
          <span className="text-xs text-neutral-400">wave {p.wave}</span>
        )}
        <span className="ml-auto text-xs text-neutral-400 group-open:hidden">details ▾</span>
      </summary>

      <dl className="space-y-1.5 border-t border-black/5 px-4 py-3 text-sm">
        <Field label="task">{p.leaf}</Field>
        <Field label="external ref">
          {p.externalRef && (
            <code className="rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-600">
              {p.externalRef}
            </code>
          )}
        </Field>
        <Field label="project">{p.project}</Field>
        <Field label="model tier">{p.modelTier}</Field>
        <Field label="task type">{p.taskType}</Field>
        <Field label="complexity">{p.complexity}</Field>
        <Field label="requires tests">{p.requiresTests}</Field>
        <Field label="wave">{typeof p.wave === 'number' ? p.wave : undefined}</Field>
        <Field label="duration">{dur}</Field>
        <Field label="spec hash">
          {p.specSha256 && (
            <code className="break-all rounded bg-neutral-100 px-1.5 py-0.5 text-xs text-neutral-600">
              {p.specSha256}
            </code>
          )}
        </Field>
        <Field label="changed files">
          {p.changedFiles && p.changedFiles.length > 0 ? (
            <ul className="space-y-0.5 font-mono text-xs text-neutral-600">
              {p.changedFiles.map((f) => (
                <li key={f}>{f}</li>
              ))}
            </ul>
          ) : undefined}
        </Field>
        <Field label="recorded">{p.timestamp ? relativeTime(p.timestamp) : undefined}</Field>
      </dl>
    </details>
  )
}
