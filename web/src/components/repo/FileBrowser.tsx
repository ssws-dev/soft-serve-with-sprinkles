import { Link } from 'react-router-dom'
import type { TreeEntry } from '../../lib/schemas'
import { useReadme, useTree } from '../../lib/queries'
import { cx, ErrorState, formatBytes, Spinner } from '../ui'
import Markdown from '../Markdown'
import Breadcrumbs from './Breadcrumbs'

function entryIcon(type: TreeEntry['type']): string {
  if (type === 'dir') return '📁'
  if (type === 'symlink') return '🔗'
  return '📄'
}

function parentPath(p: string): string {
  const i = p.lastIndexOf('/')
  return i === -1 ? '' : p.slice(0, i)
}

export default function FileBrowser({
  repo,
  refName,
  path,
}: {
  repo: string
  refName: string
  path: string
}) {
  const tree = useTree(repo, refName, path)
  const readme = useReadme(repo, refName)

  const entryLink = (e: TreeEntry) => {
    const key = e.type === 'dir' ? 'path' : 'blob'
    return `/r/${repo}?${new URLSearchParams({ ref: refName, [key]: e.path }).toString()}`
  }
  const upLink = `/r/${repo}?${new URLSearchParams({ ref: refName, path: parentPath(path) }).toString()}`

  return (
    <div className="space-y-6">
      <Breadcrumbs repo={repo} refName={refName} path={path} />

      {tree.isLoading && <Spinner />}
      {tree.error && <ErrorState message={(tree.error as Error).message} />}

      {tree.data && (
        <div className="overflow-hidden rounded-xl border border-black/5 bg-white">
          <table className="w-full text-sm">
            <tbody>
              {path && (
                <tr className="border-b border-black/5">
                  <td className="px-4 py-2" colSpan={2}>
                    <Link to={upLink} className="text-neutral-500 hover:text-raspberry">
                      ../
                    </Link>
                  </td>
                </tr>
              )}
              {tree.data.entries.map((e) => (
                <tr key={e.path} className="border-b border-black/5 last:border-0 hover:bg-neutral-50">
                  <td className="px-4 py-2">
                    <Link
                      to={entryLink(e)}
                      className="flex items-center gap-2 text-neutral-800 hover:text-raspberry"
                    >
                      <span aria-hidden>{entryIcon(e.type)}</span>
                      <span className={cx(e.type === 'dir' && 'font-medium')}>{e.name}</span>
                    </Link>
                  </td>
                  <td className="px-4 py-2 text-right text-xs text-neutral-400">
                    {e.type === 'file' ? formatBytes(e.size) : ''}
                  </td>
                </tr>
              ))}
              {tree.data.entries.length === 0 && (
                <tr>
                  <td className="px-4 py-6 text-center text-neutral-400">empty directory</td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      )}

      {path === '' && readme.data && (
        <div className="rounded-xl border border-black/5 bg-white p-6 sm:p-8">
          <Markdown>{readme.data.content}</Markdown>
        </div>
      )}
    </div>
  )
}
