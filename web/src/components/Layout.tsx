import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'

export default function Layout({ children }: { children: ReactNode }) {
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
          <a
            href="https://github.com/charmbracelet/soft-serve"
            className="text-sm text-neutral-400 transition hover:text-neutral-700"
          >
            built on Soft Serve ↗
          </a>
        </div>
      </header>
      <main className="mx-auto max-w-6xl px-6 py-8">{children}</main>
    </div>
  )
}
