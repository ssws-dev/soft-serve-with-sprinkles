import type { ReactNode } from 'react'

type Status = 'now' | 'next' | 'soon'

interface Feature {
  icon: string
  title: string
  desc: string
  status: Status
}

const features: Feature[] = [
  {
    icon: '🌐',
    title: 'Web repo browser',
    desc: 'Browse repositories, files, commit history and diffs from the browser.',
    status: 'next',
  },
  {
    icon: '🔀',
    title: 'Diff viewer',
    desc: 'Real, syntax-highlighted commit diffs right inside the SSH TUI.',
    status: 'next',
  },
  {
    icon: '🔎',
    title: 'Code search',
    desc: 'A fuzzy file finder and in-repo content search, keyboard-first.',
    status: 'soon',
  },
  {
    icon: '🧬',
    title: 'Blame',
    desc: 'Per-line authorship and the commit behind every change.',
    status: 'soon',
  },
  {
    icon: '📡',
    title: 'Activity feed',
    desc: 'Recent pushes across all of your repositories at a glance.',
    status: 'soon',
  },
  {
    icon: '🔑',
    title: 'Token auth',
    desc: 'Optional access tokens to expose private repos on the web.',
    status: 'soon',
  },
]

const statusStyles: Record<Status, string> = {
  now: 'bg-pistachio/15 text-pistachio ring-pistachio/40',
  next: 'bg-raspberry/10 text-raspberry ring-raspberry/30',
  soon: 'bg-neutral-200/70 text-neutral-500 ring-neutral-300',
}

const statusLabel: Record<Status, string> = {
  now: 'Live',
  next: 'Next up',
  soon: 'Planned',
}

function Pill({ children, status }: { children: ReactNode; status: Status }) {
  return (
    <span
      className={`inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-medium ring-1 ring-inset ${statusStyles[status]}`}
    >
      {statusLabel[status]}
      <span className="sr-only"> — {children}</span>
    </span>
  )
}

function FeatureCard({ feature }: { feature: Feature }) {
  return (
    <div className="group rounded-2xl bg-white/70 p-5 ring-1 ring-black/5 backdrop-blur transition hover:-translate-y-0.5 hover:bg-white hover:shadow-lg hover:shadow-raspberry/5">
      <div className="flex items-start justify-between gap-3">
        <div className="text-2xl">{feature.icon}</div>
        <Pill status={feature.status}>{feature.title}</Pill>
      </div>
      <h3 className="mt-3 font-semibold text-neutral-800">{feature.title}</h3>
      <p className="mt-1 text-sm leading-relaxed text-neutral-500">{feature.desc}</p>
    </div>
  )
}

export default function Home() {
  const host = window.location.hostname || 'localhost'

  return (
    <div className="min-h-full bg-linear-to-b from-cream via-cream to-vanilla">
      <div className="mx-auto max-w-5xl px-6 py-10">
        <header className="flex items-center justify-between">
          <div className="flex items-center gap-3">
            <img src="/sprinkles.svg" alt="" className="h-9 w-9 drop-shadow-sm" />
            <span className="text-lg font-semibold tracking-tight text-neutral-800">
              Soft Serve <span className="text-raspberry">with Sprinkles</span>
            </span>
          </div>
          <a
            href="https://github.com/charmbracelet/soft-serve"
            className="text-sm font-medium text-neutral-500 underline-offset-4 hover:text-neutral-800 hover:underline"
          >
            built on Soft Serve ↗
          </a>
        </header>

        <main className="mt-16">
          <span className="inline-flex items-center gap-2 rounded-full bg-white/70 px-3 py-1 text-xs font-medium text-pistachio ring-1 ring-inset ring-pistachio/30">
            <span className="h-1.5 w-1.5 rounded-full bg-pistachio" />
            Served from the single binary
          </span>

          <h1 className="mt-5 text-balance text-5xl font-bold tracking-tight text-neutral-900 sm:text-6xl">
            Git, with{' '}
            <span className="bg-linear-to-r from-raspberry to-[#ff8ab0] bg-clip-text text-transparent">
              sprinkles
            </span>{' '}
            on top.
          </h1>
          <p className="mt-5 max-w-2xl text-lg leading-relaxed text-neutral-600">
            A friendlier fork of Charm&apos;s self-hostable Git server. The same cozy SSH terminal
            UI, a brand-new web interface, and still just{' '}
            <span className="font-semibold text-neutral-800">one binary</span> to deploy.
          </p>

          <div className="mt-8 grid gap-4 sm:grid-cols-2">
            <div className="rounded-2xl bg-neutral-900 p-5 text-neutral-100 shadow-xl shadow-neutral-900/10">
              <div className="text-xs font-medium uppercase tracking-wider text-neutral-400">
                Drive it over SSH
              </div>
              <pre className="mt-2 overflow-x-auto font-mono text-sm">
                <span className="text-pistachio">$</span> ssh -p 23231 {host}
              </pre>
              <p className="mt-2 text-sm text-neutral-400">
                Browse repos in a full terminal UI — no install required.
              </p>
            </div>
            <div className="rounded-2xl bg-white/70 p-5 ring-1 ring-black/5 backdrop-blur">
              <div className="text-xs font-medium uppercase tracking-wider text-neutral-400">
                Or right here
              </div>
              <p className="mt-2 font-mono text-sm text-neutral-700">https://{host}/</p>
              <p className="mt-2 text-sm text-neutral-500">
                You&apos;re looking at it. This page ships embedded in the server binary.
              </p>
            </div>
          </div>

          <section className="mt-16">
            <div className="flex items-baseline justify-between">
              <h2 className="text-sm font-semibold uppercase tracking-wider text-neutral-500">
                The sprinkles
              </h2>
              <span className="text-xs text-neutral-400">Phase 1 · the web shell is live</span>
            </div>
            <div className="mt-4 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
              {features.map((f) => (
                <FeatureCard key={f.title} feature={f} />
              ))}
            </div>
          </section>
        </main>

        <footer className="mt-20 border-t border-black/5 pt-6 text-sm text-neutral-400">
          Soft Serve with Sprinkles — a long-lived fork for the fun of it. 🍦
        </footer>
      </div>
    </div>
  )
}
