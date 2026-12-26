import { useState } from 'react'
import { ApiError, apiDownload, repoUrl } from '../../lib/api'
import { isLive, useRunArtifacts, useRunLog } from '../../lib/queries'
import type { LogJob, LogLine, LogStep } from '../../lib/schemas'
import { cx, formatBytes } from '../ui'

// The 16-colour ANSI palette, tuned for the dark log panel. A log is shown
// on the same dark panel in both themes, the way a terminal would show it.
const PALETTE = [
  '#6b7280',
  '#f87171',
  '#4ade80',
  '#facc15',
  '#60a5fa',
  '#e879f9',
  '#22d3ee',
  '#d4d4d8',
  '#9ca3af',
  '#fca5a5',
  '#86efac',
  '#fde047',
  '#93c5fd',
  '#f0abfc',
  '#67e8f9',
  '#fafafa',
]

function Line({ line }: { line: LogLine }) {
  if (line.length === 0) return <div>{'\u00a0'}</div>
  return (
    <div>
      {line.map((span, i) => {
        const styled = span.fg !== undefined || span.bg !== undefined || span.b
        if (!styled) return <span key={i}>{span.t}</span>
        return (
          <span
            key={i}
            style={{
              color: span.fg !== undefined ? PALETTE[span.fg] : undefined,
              backgroundColor: span.bg !== undefined ? PALETTE[span.bg] : undefined,
              fontWeight: span.b ? 700 : undefined,
            }}
          >
            {span.t}
          </span>
        )
      })}
    </div>
  )
}

function Lines({ lines, dim }: { lines: LogLine[]; dim?: boolean }) {
  return (
    <div
      className={cx(
        'overflow-x-auto whitespace-pre px-4 py-2 font-mono text-xs leading-5',
        dim ? 'text-neutral-500' : 'text-neutral-200',
      )}
    >
      {lines.map((line, i) => (
        <Line key={i} line={line} />
      ))}
    </div>
  )
}

// Mark is a step's or job's verdict; running is a step with no verdict yet
// in a run that is still in flight.
function Mark({ status, running }: { status: LogStep['status']; running: boolean }) {
  if (status === 'success') return <span className="font-bold text-emerald-400">✓</span>
  if (status === 'failure') return <span className="font-bold text-red-400">✗</span>
  if (running) return <span className="font-bold text-amber-400">●</span>
  return <span className="text-neutral-600">○</span>
}

function Step({ step, running }: { step: LogStep; running: boolean }) {
  // Open what someone came to read: a failed step, and the one in progress.
  const open = step.status === 'failure' || (running && step.status === '')
  return (
    <details open={open} className="border-t border-white/5">
      <summary className="flex cursor-pointer items-center gap-2 px-4 py-1.5 text-xs text-neutral-300 hover:bg-white/5">
        <Mark status={step.status} running={running} />
        <span className="font-medium">{step.name}</span>
        {step.duration && <span className="ml-auto text-neutral-500">{step.duration}</span>}
      </summary>
      {step.lines.length > 0 ? (
        <Lines lines={step.lines} />
      ) : (
        <div className="px-4 py-2 font-mono text-xs text-neutral-600">(no output)</div>
      )}
    </details>
  )
}

function Job({ job, running }: { job: LogJob; running: boolean }) {
  const last = job.steps.length - 1
  return (
    <details open className="border-t border-white/10 first:border-0">
      <summary className="flex cursor-pointer items-center gap-2 bg-white/5 px-4 py-2 text-sm text-neutral-100">
        <Mark status={job.status} running={running} />
        <span className="font-medium">{job.workflow ? `${job.workflow} / ${job.id}` : job.id}</span>
      </summary>
      {job.info.length > 0 && <Lines lines={job.info} dim />}
      {job.steps.map((step, i) => (
        // Only a job's last step can still be running.
        <Step key={i} step={step} running={running && job.status === '' && i === last} />
      ))}
    </details>
  )
}

// Artifacts lists the files the run uploaded, each a download relayed by
// the forge. It shows nothing when there are none, or when the runner does
// not keep artifacts.
function Artifacts({
  repo,
  sha,
  context,
  live,
}: {
  repo: string
  sha: string
  context: string
  live: boolean
}) {
  const query = useRunArtifacts(repo, sha, context, live)
  const [failed, setFailed] = useState('')
  const artifacts = query.data?.artifacts ?? []
  if (artifacts.length === 0) return null
  return (
    <div className="border-b border-white/10 px-4 py-2 text-xs" data-testid="run-artifacts">
      <div className="mb-1 text-neutral-500">Artifacts</div>
      <ul className="space-y-1">
        {artifacts.map((a) => (
          <li key={a.name} className="flex items-baseline gap-3">
            <button
              type="button"
              onClick={() => {
                setFailed('')
                apiDownload(
                  repoUrl(repo, `/statuses/${sha}/artifacts/${encodeURIComponent(a.name)}`, {
                    context,
                  }),
                  a.name,
                ).catch(() => setFailed(a.name))
              }}
              className="font-mono text-sky-300 hover:underline"
            >
              ↓ {a.name}
            </button>
            <span className="text-neutral-500">{formatBytes(a.size)}</span>
            {failed === a.name && <span className="text-red-400">download failed</span>}
          </li>
        ))}
      </ul>
    </div>
  )
}

// RunLog is the log of the CI run behind one commit status, read through
// the forge and grouped into jobs and steps. It follows a run in flight.
export default function RunLog({
  repo,
  sha,
  context,
}: {
  repo: string
  sha: string
  context: string
}) {
  const query = useRunLog(repo, sha, context, true)

  if (query.isPending) {
    return <div className="bg-neutral-900 px-4 py-3 text-xs text-neutral-500">Loading log…</div>
  }
  if (query.isError) {
    const gone = query.error instanceof ApiError && query.error.status === 502
    return (
      <div className="bg-neutral-900 px-4 py-3 text-xs text-neutral-400">
        {gone
          ? 'The runner no longer has this log, or cannot be reached.'
          : `Could not load the log: ${query.error.message}`}
      </div>
    )
  }

  const { log, state, truncated, updatedAt } = query.data
  const running = isLive(state, updatedAt)
  // Pending, but silent for hours: the run was most likely killed.
  const stalled = state === 'pending' && !running
  const empty = log.preamble.length === 0 && log.jobs.length === 0 && log.epilogue.length === 0
  return (
    <div className="bg-neutral-900" data-testid="run-log">
      {running && (
        <div className="border-b border-white/10 px-4 py-1.5 text-xs text-amber-400">
          ● Running. This log updates by itself.
        </div>
      )}
      {stalled && (
        <div className="border-b border-white/10 px-4 py-1.5 text-xs text-neutral-400">
          This run never reported a result. It was probably interrupted.
        </div>
      )}
      <Artifacts repo={repo} sha={sha} context={context} live={running} />
      {empty && (
        <div className="px-4 py-3 font-mono text-xs text-neutral-600">
          {running ? '(no output yet)' : '(empty log)'}
        </div>
      )}
      {/* Before the first job, act's output is setup noise and is dimmed. A
          log with no jobs at all comes from something other than act (a
          deploy, a linter): then these lines are the whole log. */}
      {log.preamble.length > 0 && <Lines lines={log.preamble} dim={log.jobs.length > 0} />}
      {log.jobs.map((job) => (
        <Job key={`${job.workflow}/${job.id}`} job={job} running={running} />
      ))}
      {log.epilogue.length > 0 && (
        <div className="border-t border-white/10">
          <Lines lines={log.epilogue} />
        </div>
      )}
      {truncated && (
        <div className="border-t border-white/10 px-4 py-2 text-xs text-amber-400">
          This log is too long to show in full. The rest is in the plain log.
        </div>
      )}
    </div>
  )
}
