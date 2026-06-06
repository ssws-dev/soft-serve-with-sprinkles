import { useState } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useAuth } from '../lib/auth'
import SignIn from './SignIn'

export default function Layout({ children }: { children: ReactNode }) {
  const auth = useAuth()
  const [showSignIn, setShowSignIn] = useState(false)

  return (
    <div className="min-h-full bg-cream text-neutral-800">
      <header className="sticky top-0 z-10 border-b border-black/5 bg-white/70 backdrop-blur">
        <div className="mx-auto flex max-w-6xl items-center justify-between px-6 py-3">
          <Link to="/" className="flex items-center gap-2.5">
            <img src="/sprinkles.svg" alt="" className="h-7 w-7" />
            <span className="font-semibold tracking-tight">
              Soft Serve <span className="text-raspberry">with Sprinkles</span>
            </span>
          </Link>

          <div className="flex items-center gap-4 text-sm">
            {auth.isAuthenticated ? (
              <span className="flex items-center gap-2 text-neutral-500">
                <span className="hidden sm:inline">
                  signed in as{' '}
                  <span className="font-medium text-neutral-700">{auth.username}</span>
                </span>
                <button
                  type="button"
                  onClick={auth.signOut}
                  className="rounded-lg px-3 py-1.5 text-neutral-600 ring-1 ring-black/10 transition hover:bg-neutral-50"
                >
                  Sign out
                </button>
              </span>
            ) : (
              <button
                type="button"
                onClick={() => setShowSignIn(true)}
                className="rounded-lg bg-neutral-900 px-3 py-1.5 font-medium text-white transition hover:bg-neutral-700"
              >
                Sign in
              </button>
            )}
            <a
              href="https://github.com/charmbracelet/soft-serve"
              className="hidden text-neutral-400 transition hover:text-neutral-700 sm:inline"
            >
              built on Soft Serve ↗
            </a>
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-6xl px-6 py-8">{children}</main>

      {showSignIn && <SignIn onClose={() => setShowSignIn(false)} />}
    </div>
  )
}
