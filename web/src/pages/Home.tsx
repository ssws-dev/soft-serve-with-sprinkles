import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import Layout from '../components/Layout'
import Markdown from '../components/Markdown'
import { useInstanceMeta, useLanding, useRepos } from '../lib/queries'
import type { RepoMeta } from '../lib/schemas'
import { useFavorites } from '../lib/useFavorites'
import { useKeyboardNav } from '../lib/useKeyboardNav'
import { cx, Empty, ErrorState, relativeTime, Spinner } from '../components/ui'

interface Folder {
  name: string
  path: string
  count: number
}

type NavItem =
  | { kind: 'folder'; key: string; link: string; folder: Folder }
  | { kind: 'repo'; key: string; link: string; repo: RepoMeta }

// buildLevel groups repos into the folders + repos directly under `prefix`,
// treating slash-separated repo names as a directory tree of arbitrary depth.
function buildLevel(
  repos: RepoMeta[],
  prefix: string,
): { folders: Folder[]; repoCards: RepoMeta[] } {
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

function FolderCard({
  folder,
  to,
  selected,
  idx,
}: {
  folder: Folder
  to: string
  selected: boolean
  idx: number
}) {
  return (
    <Link
      to={to}
      data-idx={idx}
      className={cx(
        'group flex items-center gap-3 rounded-2xl border bg-white/70 p-5 transition hover:-translate-y-0.5 hover:bg-white hover:shadow-lg hover:shadow-raspberry/5',
        selected ? 'border-raspberry ring-2 ring-raspberry/40' : 'border-black/5',
      )}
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

function RepoCard({
  repo,
  selected,
  idx,
  favored,
  onToggleFav,
}: {
  repo: RepoMeta
  selected: boolean
  idx: number
  favored: boolean
  onToggleFav: () => void
}) {
  return (
    <div className="relative">
      <Link
        to={`/r/${repo.name}`}
        data-idx={idx}
        className={cx(
          'group block rounded-2xl border bg-white p-5 pr-12 transition hover:-translate-y-0.5 hover:shadow-lg hover:shadow-raspberry/5',
          selected ? 'border-raspberry ring-2 ring-raspberry/40' : 'border-black/5',
        )}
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
      <button
        type="button"
        aria-label={favored ? 'Unfavorite' : 'Favorite'}
        aria-pressed={favored}
        onClick={(e) => {
          e.preventDefault()
          e.stopPropagation()
          onToggleFav()
        }}
        className={cx(
          'absolute right-3 top-3 rounded-full p-1 text-lg leading-none transition',
          favored ? 'text-raspberry' : 'text-neutral-300 hover:text-neutral-500',
        )}
      >
        {favored ? '★' : '☆'}
      </button>
    </div>
  )
}

function HelpOverlay({ onClose }: { onClose: () => void }) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  const rows: [string, string][] = [
    ['j / k', 'move down / up'],
    ['h / l', 'up a level / open'],
    ['enter', 'open selected'],
    ['g g / G', 'first / last'],
    ['/', 'focus search'],
    ['f', 'favorite selected'],
    ['esc', 'clear / close'],
    ['?', 'toggle this help'],
  ]
  return (
    <div
      className="fixed inset-0 z-20 flex items-center justify-center bg-scrim/30 p-4"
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

export default function Home() {
  const repos = useRepos()
  const navigate = useNavigate()
  const [sp, setSp] = useSearchParams()
  const { favorites, isFavorite, toggle } = useFavorites()
  const searchRef = useRef<HTMLInputElement>(null)
  const gridRef = useRef<HTMLDivElement>(null)
  const [showHelp, setShowHelp] = useState(false)

  // On a white-labeled host the server only returns repos under the tenant's
  // prefix, so the folder view starts there instead of showing one lonely
  // top-level folder; the prefix is still part of every name and link.
  const meta = useInstanceMeta()
  const root = meta.data?.tenant?.prefix.replace(/\/+$/, '') ?? ''
  const path = sp.get('path') ?? root
  const q = (sp.get('q') ?? '').trim()
  const host = window.location.hostname || 'localhost'

  // A tenant may have a landing page (a Markdown file in one of its repos)
  // shown at its root, optionally instead of the repository list. If the
  // file isn't there (yet), the page looks like any other tenant's.
  const landingMeta = meta.data?.tenant?.landing
  const landing = useLanding(Boolean(landingMeta))
  const hasLanding = Boolean(landingMeta && landing.data)
  // Don't flash the stock hero while the landing is still on its way.
  const showHero = !hasLanding && !(landingMeta && landing.isPending)

  const all = repos.data?.repos ?? []
  const atRoot = path === root && !q
  const showRepos = !(atRoot && hasLanding && landingMeta?.hide_repos)
  const { folders, repoCards } = useMemo(() => buildLevel(all, path), [all, path])
  const results = useMemo(
    () => (q ? all.filter((r) => r.name.toLowerCase().includes(q.toLowerCase())) : []),
    [all, q],
  )
  const favRepos = useMemo(
    () =>
      atRoot
        ? favorites
            .map((n) => all.find((r) => r.name === n))
            .filter((r): r is RepoMeta => Boolean(r))
        : [],
    [atRoot, favorites, all],
  )
  const favSet = useMemo(() => new Set(favRepos.map((r) => r.name)), [favRepos])

  const folderLink = (p: string) => `/?${new URLSearchParams({ path: p }).toString()}`

  // Flat, ordered nav list matching DOM render order (favorites, folders, repos).
  const navItems = useMemo<NavItem[]>(() => {
    if (!showRepos) return []
    if (q) {
      return results.map((r) => ({ kind: 'repo', key: r.name, link: `/r/${r.name}`, repo: r }))
    }
    const items: NavItem[] = []
    for (const r of favRepos)
      items.push({ kind: 'repo', key: `fav:${r.name}`, link: `/r/${r.name}`, repo: r })
    for (const f of folders)
      items.push({ kind: 'folder', key: `dir:${f.path}`, link: folderLink(f.path), folder: f })
    for (const r of repoCards) {
      if (atRoot && favSet.has(r.name)) continue // already pinned above
      items.push({ kind: 'repo', key: r.name, link: `/r/${r.name}`, repo: r })
    }
    return items
  }, [showRepos, q, results, favRepos, folders, repoCards, atRoot, favSet])

  const setQuery = (v: string) => {
    const next = new URLSearchParams(sp)
    if (v) next.set('q', v)
    else next.delete('q')
    setSp(next, { replace: true })
  }

  const goToPath = (p: string) => {
    const next = new URLSearchParams(sp)
    if (p) next.set('path', p)
    else next.delete('path')
    next.delete('q')
    setSp(next)
  }

  const { index, setIndex } = useKeyboardNav({
    count: navItems.length,
    onActivate: (i) => {
      const it = navItems[i]
      if (it) navigate(it.link)
    },
    onParent: () => {
      if (q) {
        setQuery('')
      } else if (path && path !== root) {
        const i = path.lastIndexOf('/')
        goToPath(i === -1 ? '' : path.slice(0, i))
      }
    },
    onFavorite: (i) => {
      const it = navItems[i]
      if (it?.kind === 'repo') toggle(it.repo.name)
    },
    onFocusSearch: () => searchRef.current?.focus(),
    onHelp: () => setShowHelp((s) => !s),
  })

  // Reset the selection when the view changes, and keep it scrolled into view.
  useEffect(() => setIndex(-1), [path, q, setIndex])
  useEffect(() => {
    if (index < 0) return
    gridRef.current?.querySelector<HTMLElement>(`[data-idx="${index}"]`)?.scrollIntoView({
      block: 'nearest',
    })
  }, [index])

  const renderItem = (item: NavItem, idx: number) =>
    item.kind === 'folder' ? (
      <FolderCard
        key={item.key}
        folder={item.folder}
        to={item.link}
        selected={idx === index}
        idx={idx}
      />
    ) : (
      <RepoCard
        key={item.key}
        repo={item.repo}
        selected={idx === index}
        idx={idx}
        favored={isFavorite(item.repo.name)}
        onToggleFav={() => toggle(item.repo.name)}
      />
    )

  // Breadcrumb segments below the root; on a tenant host the prefix is implied.
  const rel = root ? (path.startsWith(root + '/') ? path.slice(root.length + 1) : '') : path
  const segments = rel ? rel.split('/') : []
  const fullPath = (sub: string) => (root ? (sub ? `${root}/${sub}` : root) : sub)
  const favCount = favRepos.length

  return (
    <Layout>
      {atRoot && hasLanding && landing.data && (
        <section
          className="mb-8 rounded-2xl border border-black/5 bg-white/70 p-6 sm:p-8"
          data-testid="landing"
        >
          <Markdown
            base={{ repo: landing.data.repo, ref: landing.data.ref, path: landing.data.path }}
          >
            {landing.data.content}
          </Markdown>
        </section>
      )}
      {atRoot && showHero && (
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

      {showRepos && (
        <>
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
                        <Link
                          to={folderLink(fullPath(sub))}
                          className="text-neutral-500 hover:text-raspberry"
                        >
                          {seg}
                        </Link>
                      )}
                    </span>
                  )
                })}
              {q && <span className="text-neutral-400">· search “{q}”</span>}
            </nav>
            <input
              ref={searchRef}
              type="search"
              value={q}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search all repositories…  ( / )"
              className="w-full rounded-lg border border-black/10 bg-white px-3 py-1.5 text-sm text-neutral-700 shadow-sm focus:border-raspberry focus:outline-none sm:w-72"
            />
          </div>

          {repos.isLoading && <Spinner />}
          {repos.error && <ErrorState message={(repos.error as Error).message} />}

          {repos.data && (
            <div ref={gridRef}>
              {q ? (
                results.length === 0 ? (
                  <Empty>No repositories match “{q}”.</Empty>
                ) : (
                  <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                    {navItems.map((it, i) => renderItem(it, i))}
                  </div>
                )
              ) : navItems.length === 0 ? (
                <Empty>No repositories here.</Empty>
              ) : (
                <div className="space-y-8">
                  {favCount > 0 && (
                    <section>
                      <h2 className="mb-3 flex items-center gap-1.5 text-sm font-semibold uppercase tracking-wider text-neutral-500">
                        <span className="text-raspberry">★</span> Favorites
                      </h2>
                      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                        {navItems.slice(0, favCount).map((it, i) => renderItem(it, i))}
                      </div>
                    </section>
                  )}
                  {navItems.length > favCount && (
                    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                      {navItems.slice(favCount).map((it, i) => renderItem(it, favCount + i))}
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          <p className="mt-12 text-center text-xs text-neutral-300">
            <span className="font-mono">j/k</span> move · <span className="font-mono">enter</span>{' '}
            open · <span className="font-mono">/</span> search ·{' '}
            <span className="font-mono">f</span> favorite · <span className="font-mono">?</span>{' '}
            shortcuts
          </p>
        </>
      )}

      {showHelp && <HelpOverlay onClose={() => setShowHelp(false)} />}
    </Layout>
  )
}
