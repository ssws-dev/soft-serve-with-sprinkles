import { useEffect } from 'react'

/** A small modal listing keyboard shortcuts. Dismisses on Esc or backdrop click. */
export default function KeyboardHelp({
  rows,
  onClose,
}: {
  rows: [string, string][]
  onClose: () => void
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  return (
    <div
      className="fixed inset-0 z-20 flex items-center justify-center bg-black/30 p-4"
      onClick={onClose}
    >
      <div
        className="w-full max-w-sm rounded-2xl bg-white p-6 shadow-xl"
        onClick={(e) => e.stopPropagation()}
      >
        <h2 className="mb-4 font-semibold text-neutral-800">Keyboard shortcuts</h2>
        <dl className="space-y-2 text-sm">
          {rows.map(([k, d]) => (
            <div key={k} className="flex items-center justify-between gap-4">
              <dt className="font-mono text-neutral-500">{k}</dt>
              <dd className="text-neutral-700">{d}</dd>
            </div>
          ))}
        </dl>
        <button
          type="button"
          onClick={onClose}
          className="mt-6 w-full rounded-lg bg-neutral-900 py-2 text-sm font-medium text-white transition hover:bg-neutral-700"
        >
          Close
        </button>
      </div>
    </div>
  )
}
