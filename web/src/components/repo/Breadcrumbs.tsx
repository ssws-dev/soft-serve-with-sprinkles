import { Link } from 'react-router-dom'

export default function Breadcrumbs({
  repo,
  refName,
  path,
}: {
  repo: string
  refName: string
  path: string
}) {
  const parts = path ? path.split('/') : []
  const dirLink = (p: string) =>
    `/r/${repo}?${new URLSearchParams(p ? { ref: refName, path: p } : { ref: refName }).toString()}`

  return (
    <nav className="flex flex-wrap items-center gap-1 text-sm text-neutral-500">
      <Link to={dirLink('')} className="font-medium text-neutral-700 hover:text-raspberry">
        {repo.split('/').pop()}
      </Link>
      {parts.map((part, i) => {
        const sub = parts.slice(0, i + 1).join('/')
        const isLast = i === parts.length - 1
        return (
          <span key={sub} className="flex items-center gap-1">
            <span className="text-neutral-300">/</span>
            {isLast ? (
              <span className="text-neutral-700">{part}</span>
            ) : (
              <Link to={dirLink(sub)} className="hover:text-raspberry">
                {part}
              </Link>
            )}
          </span>
        )
      })}
    </nav>
  )
}
