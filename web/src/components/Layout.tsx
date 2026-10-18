import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useAuth } from '../lib/auth'
import { useInstanceMeta } from '../lib/queries'
import { DEFAULT_LOGO, DEFAULT_TITLE, useSkin } from '../lib/skin'
import { useTheme } from '../lib/theme'
import SignIn from './SignIn'

// The apt default config ships name: "Soft Serve"; only a deliberately set
// name is worth a chip in the header.
const DEFAULT_INSTANCE_NAME = 'Soft Serve'

export default function Layout({ children }: { children: ReactNode }) {
  const auth = useAuth()
  const { theme, toggle } = useTheme()
  const [showSignIn, setShowSignIn] = useState(false)
  const meta = useInstanceMeta()
  const skin = useSkin()
  // A skinned instance has its own wordmark and logo (config `skin:`);
  // otherwise it's the stock two-tone "Soft Serve with Sprinkles".
  const title = skin?.title || DEFAULT_TITLE
  const logo = skin?.logo || DEFAULT_LOGO
  // The name chip is the instance's own name (config `name:`). On a
  // white-labeled host that name belongs to the bare instance, not to the
  // tenant the visitor sees, so it stays off there.
  const instanceName =
    meta.data &&
    !meta.data.tenant &&
    meta.data.name !== DEFAULT_INSTANCE_NAME &&
    meta.data.name !== title
      ? meta.data.name
      : undefined

  useEffect(() => {
    document.title = instanceName ? `${instanceName} · ${title}` : title
  }, [instanceName, title])

  return (
    <div className="min-h-full bg-cream text-neutral-800">
      <header className="sticky top-0 z-10 border-b border-black/5 bg-white/70 backdrop-blur">
        <div className="mx-auto flex max-w-6xl items-center justify-between px-6 py-3">
          <div className="flex items-center gap-2.5">
            <Link to="/" className="flex items-center gap-2.5">
              <img src={logo} alt="" className="h-7 w-7 object-contain" />
              <span className="font-semibold tracking-tight">
                {skin?.title ? (
                  skin.title
                ) : (
                  <>
                    Soft Serve <span className="text-raspberry">with Sprinkles</span>
                  </>
                )}
              </span>
            </Link>
            {instanceName && (
              <span
                className="rounded-full bg-raspberry/10 px-2.5 py-0.5 text-xs font-semibold text-raspberry"
                title="This server's name (config: name)"
              >
                {instanceName}
              </span>
            )}
          </div>

          <div className="flex items-center gap-4 text-sm">
            {auth.isAuthenticated ? (
              <span className="flex items-center gap-2 text-neutral-500">
                <span className="hidden sm:inline">
                  signed in as <span className="font-medium text-neutral-700">{auth.username}</span>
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
            <button
              type="button"
              onClick={toggle}
              aria-label={theme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'}
              title={theme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'}
              className="rounded-lg px-2.5 py-1.5 text-neutral-600 ring-1 ring-black/10 transition hover:bg-neutral-50"
            >
              {theme === 'dark' ? '☀' : '☾'}
            </button>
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
