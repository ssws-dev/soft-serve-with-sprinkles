import { useMemo } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import Layout from '../components/Layout'
import { useRepos } from '../lib/queries'
import type { RepoMeta } from '../lib/schemas'
import { Empty, ErrorState, relativeTime, Spinner } from '../components/ui'

interface Folder {
  name: string
  path: string
  count: number
}

// buildLevel groups repos into the folders + repos directly under `prefix`,
// treating slash-separated repo names as a directory tree of arbitrary depth.
function buildLevel(repos: RepoMeta[], prefix: string): { folders: Folder[]; repoCards: RepoMeta[] } {
  const base = prefix ? prefix + '/' : ''
  const folderCounts = new Map<string, number>()
  const repoCards: RepoMeta[] = []
  for (const r of repos) {
    if (prefix && r.name !== prefix && !r.name.startsWith(base)) continue
    const rest = r.name === prefix ? '' : r.name.slice(base.length)
    const slash = rest.indexOf('/')
    if (rest === '' || slash === -1) {
      repoCards.push(r)
    } else {
      const seg = rest.slice(0, slash)
      folderCounts.set(seg, (folderCounts.get(seg) ?? 0) + 1)
    }
  }
  const folders = [...folderCounts.entries()]
    .map(([name, count]) => ({ name, path: base + name, count }))
    .sort((a, b) => a.name.localeCompare(b.name))
  repoCards.sort((a, b) => a.name.localeCompare(b.name))
  return { folders, repoCards }
}

function RepoCard({ repo }: { repo: RepoMeta }) {
  return (
    <Link
      to={`/r/${repo.name}`}
      className="group rounded-2xl border border-black/5 bg-white p-5 transition hover:-translate-y-0.5 hover:shadow-lg hover:shadow-raspberry/5"
    >
      <h3 className="font-semibold text-neutral-800 group-hover:text-raspberry">
        {repo.projectName || repo.name.split('/').pop()}
      </h3>
      <p className="mt-1 line-clamp-2 min-h-[2.5rem] text-sm text-neutral-500">
        {repo.description || 'No description'}
      </p>
      <div className="mt-4 flex items-center gap-2 text-xs text-neutral-400">
        <span className="truncate font-mono">{repo.name}</span>
        <span>·</span>
        <span className="shrink-0">updated {relativeTime(repo.updatedAt)}</span>
      </div>
    </Link>
  )
}

function FolderCard({ folder, to }: { folder: Folder; to: string }) {
  return (
    <Link
      to={to}
      className="group flex items-center gap-3 rounded-2xl border border-black/5 bg-white/70 p-5 transition hover:-translate-y-0.5 hover:bg-white hover:shadow-lg hover:shadow-raspberry/5"
    >
      <span className="text-2xl" aria-hidden>
        📁
      </span>
      <div className="min-w-0">
        <h3 className="truncate font-semibold text-neutral-800 group-hover:text-raspberry">
          {folder.name}
        </h3>
        <p className="text-xs text-neutral-400">
          {folder.count} repo{folder.count === 1 ? '' : 's'}
        </p>
      </div>
    </Link>
  )
}

export default function Home() {
  const repos = useRepos()
  const [sp, setSp] = useSearchParams()
  const path = sp.get('path') ?? ''
  const q = (sp.get('q') ?? '').trim()
  const host = window.location.hostname || 'localhost'

  const all = repos.data?.repos ?? []
  const { folders, repoCards } = useMemo(() => buildLevel(all, path), [all, path])
  const results = useMemo(
    () => (q ? all.filter((r) => r.name.toLowerCase().includes(q.toLowerCase())) : []),
    [all, q],
  )

  const folderLink = (p: string) => `/?${new URLSearchParams({ path: p }).toString()}`
  const segments = path ? path.split('/') : []

  const setQuery = (v: string) => {
    const next = new URLSearchParams(sp)
    if (v) next.set('q', v)
    else next.delete('q')
    setSp(next, { replace: true })
  }

  return (
    <Layout>
      {path === '' && !q && (
        <section className="mb-8">
          <h1 className="text-3xl font-bold tracking-tight text-neutral-900 sm:text-4xl">
            Git, with{' '}
            <span className="bg-linear-to-r from-raspberry to-[#ff8ab0] bg-clip-text text-transparent">
              sprinkles
            </span>{' '}
            on top.
          </h1>
          <p className="mt-2 max-w-2xl text-neutral-600">
            Browse the repositories below, or drive it from the terminal with{' '}
            <code className="rounded bg-neutral-900 px-1.5 py-0.5 text-xs text-neutral-100">
              ssh -p 23231 {host}
            </code>
            .
          </p>
        </section>
      )}

      <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
        <nav className="flex flex-wrap items-center gap-1 text-sm">
          <Link to="/" className="font-semibold text-neutral-700 hover:text-raspberry">
            Repositories
          </Link>
          {!q &&
            segments.map((seg, i) => {
              const sub = segments.slice(0, i + 1).join('/')
              const isLast = i === segments.length - 1
              return (
                <span key={sub} className="flex items-center gap-1">
                  <span className="text-neutral-300">/</span>
                  {isLast ? (
                    <span className="text-neutral-500">{seg}</span>
                  ) : (
                    <Link to={folderLink(sub)} className="text-neutral-500 hover:text-raspberry">
                      {seg}
                    </Link>
                  )}
                </span>
              )
            })}
          {q && <span className="text-neutral-400">· search “{q}”</span>}
        </nav>
        <input
          type="search"
          value={q}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Search all repositories…"
          className="w-full rounded-lg border border-black/10 bg-white px-3 py-1.5 text-sm text-neutral-700 shadow-sm focus:border-raspberry focus:outline-none sm:w-64"
        />
      </div>

      {repos.isLoading && <Spinner />}
      {repos.error && <ErrorState message={(repos.error as Error).message} />}

      {repos.data &&
        (q ? (
          results.length === 0 ? (
            <Empty>No repositories match “{q}”.</Empty>
          ) : (
            <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
              {results.map((r) => (
                <RepoCard key={r.name} repo={r} />
              ))}
            </div>
          )
        ) : folders.length === 0 && repoCards.length === 0 ? (
          <Empty>No repositories here.</Empty>
        ) : (
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {folders.map((f) => (
              <FolderCard key={f.path} folder={f} to={folderLink(f.path)} />
            ))}
            {repoCards.map((r) => (
              <RepoCard key={r.name} repo={r} />
            ))}
          </div>
        ))}
    </Layout>
  )
}
