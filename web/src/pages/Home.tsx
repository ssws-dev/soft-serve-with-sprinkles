import { Link } from 'react-router-dom'
import Layout from '../components/Layout'
import { useRepos } from '../lib/queries'
import { Badge, Empty, ErrorState, relativeTime, Spinner } from '../components/ui'

export default function Home() {
  const repos = useRepos()
  const host = window.location.hostname || 'localhost'

  return (
    <Layout>
      <section className="mb-10">
        <h1 className="text-3xl font-bold tracking-tight text-neutral-900 sm:text-4xl">
          Git, with{' '}
          <span className="bg-linear-to-r from-raspberry to-[#ff8ab0] bg-clip-text text-transparent">
            sprinkles
          </span>{' '}
          on top.
        </h1>
        <p className="mt-2 max-w-2xl text-neutral-600">
          A friendlier fork of Soft Serve — browse the repositories below, or drive it all from the
          terminal with{' '}
          <code className="rounded bg-neutral-900 px-1.5 py-0.5 text-xs text-neutral-100">
            ssh -p 23231 {host}
          </code>
          .
        </p>
      </section>

      <section className="mb-5 flex items-baseline justify-between">
        <h2 className="text-sm font-semibold uppercase tracking-wider text-neutral-500">
          Repositories
        </h2>
        {repos.data && (
          <span className="text-xs text-neutral-400">{repos.data.repos.length} public</span>
        )}
      </section>

      {repos.isLoading && <Spinner />}
      {repos.error && <ErrorState message={(repos.error as Error).message} />}
      {repos.data && repos.data.repos.length === 0 && <Empty>No public repositories yet.</Empty>}

      {repos.data && repos.data.repos.length > 0 && (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {repos.data.repos.map((r) => (
            <Link
              key={r.name}
              to={`/r/${r.name}`}
              className="group rounded-2xl border border-black/5 bg-white p-5 transition hover:-translate-y-0.5 hover:shadow-lg hover:shadow-raspberry/5"
            >
              <div className="flex items-start justify-between gap-2">
                <h3 className="font-semibold text-neutral-800 group-hover:text-raspberry">
                  {r.projectName || r.name}
                </h3>
                {r.mirror && <Badge>mirror</Badge>}
              </div>
              <p className="mt-1 line-clamp-2 min-h-[2.5rem] text-sm text-neutral-500">
                {r.description || 'No description'}
              </p>
              <div className="mt-4 flex items-center gap-2 text-xs text-neutral-400">
                <span className="truncate font-mono">{r.name}</span>
                <span>·</span>
                <span className="shrink-0">updated {relativeTime(r.updatedAt)}</span>
              </div>
            </Link>
          ))}
        </div>
      )}
    </Layout>
  )
}
