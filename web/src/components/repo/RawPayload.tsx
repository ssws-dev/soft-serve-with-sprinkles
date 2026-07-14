// RawPayload renders a pipeline object the server couldn't decode (an unknown
// schema version, or a body that wasn't valid JSON) as pretty-printed JSON,
// so a future format degrades to a raw view instead of a broken page. The
// payloads are versioned JSON precisely so this fallback stays meaningful.

function pretty(raw: string | undefined): string {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

export function RawPayload({ label, note, raw }: { label: string; note?: string; raw?: string }) {
  return (
    <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
      <div className="flex flex-wrap items-center gap-2 border-b border-black/5 bg-neutral-50 px-4 py-2 text-xs">
        <span className="font-medium text-neutral-700">{label}</span>
        {note && <span className="text-neutral-400">{note}</span>}
      </div>
      <pre className="overflow-x-auto px-4 py-3 font-mono text-xs text-neutral-600">
        {pretty(raw)}
      </pre>
    </div>
  )
}
