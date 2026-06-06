import { useState } from 'react'
import { useAuth } from '../lib/auth'

export default function SignIn({ onClose }: { onClose: () => void }) {
  const auth = useAuth()
  const [token, setToken] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const host = window.location.hostname || 'your-host'

  const submit = async () => {
    const t = token.trim()
    if (!t) return
    setBusy(true)
    setError(null)
    try {
      // Validate the token before persisting it.
      const res = await fetch('/api/v1/user', {
        headers: { Accept: 'application/json', Authorization: `token ${t}` },
      })
      const data = (await res.json()) as { authenticated?: boolean }
      if (data.authenticated) {
        auth.signIn(t)
        onClose()
      } else {
        setError('That token didn’t authenticate. Check it and try again.')
      }
    } catch {
      setError('Couldn’t reach the server.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div
      className="fixed inset-0 z-30 flex items-center justify-center bg-black/30 p-4"
      onClick={onClose}
    >
      <div
        className="w-full max-w-md rounded-2xl bg-white p-6 shadow-xl"
        onClick={(e) => e.stopPropagation()}
      >
        <h2 className="font-semibold text-neutral-800">Sign in</h2>
        <p className="mt-1 text-sm text-neutral-500">
          Paste a Soft Serve access token to browse your private repositories.
        </p>
        <input
          autoFocus
          type="password"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') submit()
            if (e.key === 'Escape') onClose()
          }}
          placeholder="access token"
          className="mt-4 w-full rounded-lg border border-black/10 px-3 py-2 text-sm focus:border-raspberry focus:outline-none"
        />
        {error && <p className="mt-2 text-sm text-red-600">{error}</p>}
        <p className="mt-3 text-xs text-neutral-400">Create one over SSH:</p>
        <code className="mt-1 block overflow-x-auto rounded bg-neutral-900 px-3 py-2 text-xs text-neutral-100">
          ssh -p 23231 {host} token create web
        </code>
        <div className="mt-5 flex justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg px-4 py-2 text-sm text-neutral-600 transition hover:bg-neutral-100"
          >
            Cancel
          </button>
          <button
            type="button"
            onClick={submit}
            disabled={busy || !token.trim()}
            className="rounded-lg bg-neutral-900 px-4 py-2 text-sm font-medium text-white transition hover:bg-neutral-700 disabled:opacity-40"
          >
            {busy ? 'Checking…' : 'Sign in'}
          </button>
        </div>
      </div>
    </div>
  )
}
