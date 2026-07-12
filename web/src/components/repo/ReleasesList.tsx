import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useReleases } from '../../lib/queries'
import type { Release } from '../../lib/schemas'
import { Badge, Empty, ErrorState, formatBytes, relativeTime, SignaturePill, Spinner } from '../ui'
import Markdown from '../Markdown'

function downloadUrl(repo: string, tag: string, format: 'tar.gz' | 'zip'): string {
  const qs = new URLSearchParams({ ref: tag, format })
  return `/api/v1/repos/${repo}/archive?${qs.toString()}`
}

function assetUrl(repo: string, tag: string, name: string): string {
  return `/api/v1/repos/${repo}/releases/${encodeURIComponent(tag)}/assets/${encodeURIComponent(name)}`
}

function ReleaseCard({ repo, release }: { repo: string; release: Release }) {
  const commitLink = `/r/${repo}?${new URLSearchParams({ sha: release.targetSha }).toString()}`
  return (
    <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-black/5 bg-neutral-50 px-4 py-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-base font-bold tracking-tight text-neutral-900">
            {release.name}
          </span>
          {!release.annotated && <Badge>lightweight tag</Badge>}
          <SignaturePill sig={release.signature} />
          <span className="text-xs text-neutral-400">
            {release.tagger ? `${release.tagger.name} · ` : ''}
            {relativeTime(release.date)} ·{' '}
            <Link to={commitLink} className="font-mono hover:text-raspberry">
              {release.targetSha.slice(0, 7)}
            </Link>
          </span>
        </div>
        <div className="flex items-center gap-2 text-xs">
          <a
            href={downloadUrl(repo, release.tag, 'tar.gz')}
            className="rounded-md px-2 py-1 text-neutral-600 ring-1 ring-black/10 transition hover:bg-neutral-100"
          >
            ↓ tar.gz
          </a>
          <a
            href={downloadUrl(repo, release.tag, 'zip')}
            className="rounded-md px-2 py-1 text-neutral-600 ring-1 ring-black/10 transition hover:bg-neutral-100"
          >
            ↓ zip
          </a>
        </div>
      </div>
      {release.notes && (
        <div className="px-4 py-3 text-sm">
          <Markdown>{release.notes}</Markdown>
        </div>
      )}
      {release.assets.length > 0 && (
        <div className="border-t border-black/5 px-4 py-3">
          <h4 className="mb-2 text-xs font-semibold uppercase tracking-wide text-neutral-400">
            Assets
          </h4>
          <ul className="space-y-1">
            {release.assets.map((asset) => (
              <li key={asset.name} className="flex items-baseline justify-between gap-3 text-sm">
                <a
                  href={assetUrl(repo, release.tag, asset.name)}
                  className="truncate font-mono text-raspberry hover:underline"
                >
                  ↓ {asset.name}
                </a>
                <span className="shrink-0 text-xs text-neutral-400">{formatBytes(asset.size)}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

export default function ReleasesList({ repo }: { repo: string }) {
  const [page, setPage] = useState(1)
  const query = useReleases(repo, page)
  const releases = query.data?.releases ?? []
  const totalPages = query.data ? Math.max(1, Math.ceil(query.data.total / query.data.perPage)) : 1

  return (
    <div className="space-y-4">
      {query.isLoading && <Spinner />}
      {query.error && <ErrorState message={(query.error as Error).message} />}
      {query.data && releases.length === 0 && (
        <Empty>
          <p>No releases.</p>
          <p className="mt-2">
            Tags become releases — annotated tags (
            <code className="rounded bg-neutral-100 px-1.5 py-0.5">git tag -a v1.0.0 -m "…"</code>)
            bring their message along as release notes.
          </p>
        </Empty>
      )}

      {releases.map((release) => (
        <ReleaseCard key={release.tag} repo={repo} release={release} />
      ))}

      {totalPages > 1 && (
        <div className="flex items-center justify-between text-sm">
          <button
            type="button"
            disabled={page <= 1}
            onClick={() => setPage((p) => Math.max(1, p - 1))}
            className="rounded-lg px-3 py-1.5 text-neutral-600 ring-1 ring-black/10 transition hover:bg-neutral-50 disabled:opacity-40"
          >
            ← Newer
          </button>
          <span className="text-neutral-400">
            Page {page} of {totalPages}
          </span>
          <button
            type="button"
            disabled={page >= totalPages}
            onClick={() => setPage((p) => p + 1)}
            className="rounded-lg px-3 py-1.5 text-neutral-600 ring-1 ring-black/10 transition hover:bg-neutral-50 disabled:opacity-40"
          >
            Older →
          </button>
        </div>
      )}
    </div>
  )
}
