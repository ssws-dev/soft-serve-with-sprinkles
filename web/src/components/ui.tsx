import { useState } from 'react'
import type { ReactNode } from 'react'

export function cx(...classes: (string | false | null | undefined)[]): string {
  return classes.filter(Boolean).join(' ')
}

export function Spinner({ label }: { label?: string }) {
  return (
    <div className="flex items-center gap-3 py-10 text-sm text-neutral-400">
      <span className="h-4 w-4 animate-spin rounded-full border-2 border-neutral-300 border-t-raspberry" />
      {label ?? 'Loading…'}
    </div>
  )
}

export function ErrorState({ message }: { message: string }) {
  return (
    <div className="rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">
      {message}
    </div>
  )
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="py-12 text-center text-sm text-neutral-400">{children}</div>
}

// SignaturePill renders a commit/tag signature verdict: green "Verified"
// when the signature checked out against a registered user key, a muted
// "Signed" when a signature exists but couldn't be attributed.
export function SignaturePill({
  sig,
}: {
  sig?: { present: boolean; verified: boolean; signer?: string } | null
}) {
  if (!sig?.present) return null
  if (sig.verified) {
    return (
      <span
        title={sig.signer ? `Signed by ${sig.signer}'s registered key` : 'Verified signature'}
        className="inline-flex items-center gap-1 rounded-full bg-green-50 px-2 py-0.5 text-xs font-medium text-green-700 ring-1 ring-inset ring-green-200"
      >
        ✓ Verified
      </span>
    )
  }
  return (
    <span
      title="Signed, but not by a key registered with this server"
      className="inline-flex items-center rounded-full bg-neutral-100 px-2 py-0.5 text-xs font-medium text-neutral-500 ring-1 ring-inset ring-neutral-200"
    >
      Signed
    </span>
  )
}

type Tone = 'neutral' | 'raspberry' | 'pistachio'

export function Badge({ children, tone = 'neutral' }: { children: ReactNode; tone?: Tone }) {
  const tones: Record<Tone, string> = {
    neutral: 'bg-neutral-100 text-neutral-600 ring-neutral-200',
    raspberry: 'bg-raspberry/10 text-raspberry ring-raspberry/30',
    pistachio: 'bg-pistachio/15 text-pistachio ring-pistachio/40',
  }
  return (
    <span
      className={cx(
        'inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ring-1 ring-inset',
        tones[tone],
      )}
    >
      {children}
    </span>
  )
}

export function CopyButton({ value, label }: { value: string; label?: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <button
      type="button"
      onClick={() => {
        navigator.clipboard?.writeText(value)
        setCopied(true)
        window.setTimeout(() => setCopied(false), 1200)
      }}
      className="rounded-md px-2 py-1 text-xs text-neutral-500 ring-1 ring-black/10 transition hover:bg-neutral-50"
    >
      {copied ? 'Copied!' : (label ?? 'Copy')}
    </button>
  )
}

export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(1)} MB`
}

export function relativeTime(iso: string): string {
  const then = new Date(iso).getTime()
  if (Number.isNaN(then)) return ''
  const sec = Math.round((Date.now() - then) / 1000)
  const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })
  const table: [number, Intl.RelativeTimeFormatUnit, number][] = [
    [60, 'second', 1],
    [3600, 'minute', 60],
    [86400, 'hour', 3600],
    [2592000, 'day', 86400],
    [31536000, 'month', 2592000],
    [Number.POSITIVE_INFINITY, 'year', 31536000],
  ]
  for (const [limit, unit, div] of table) {
    if (Math.abs(sec) < limit) return rtf.format(-Math.round(sec / div), unit)
  }
  return ''
}
