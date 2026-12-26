import { useNavigate } from 'react-router-dom'
import { useBlob } from '../../lib/queries'
import { useListNav } from '../../lib/useKeyboardNav'
import { ErrorState, formatBytes, Spinner } from '../ui'
import KeyboardHelp from '../KeyboardHelp'
import Breadcrumbs from './Breadcrumbs'
import CodeView from '../CodeView'
import Markdown from '../Markdown'

const HELP: [string, string][] = [
  ['h / ←', 'back to files'],
  ['? / esc', 'help / close'],
]

function parentOf(p: string): string {
  const i = p.lastIndexOf('/')
  return i === -1 ? '' : p.slice(0, i)
}

export default function BlobView({
  repo,
  refName,
  path,
}: {
  repo: string
  refName: string
  path: string
}) {
  const navigate = useNavigate()
  const blob = useBlob(repo, refName, path)
  const isMarkdown = /\.(md|markdown)$/i.test(path)
  const dir = parentOf(path)

  const { help, setHelp } = useListNav({
    count: 0,
    onParent: () =>
      navigate(
        `/r/${repo}?${new URLSearchParams(dir ? { ref: refName, path: dir } : { ref: refName }).toString()}`,
      ),
  })

  return (
    <div className="space-y-4">
      <Breadcrumbs repo={repo} refName={refName} path={path} />

      {blob.isLoading && <Spinner />}
      {blob.error && <ErrorState message={(blob.error as Error).message} />}

      {blob.data && (
        <>
          <div className="flex items-center justify-between text-xs text-neutral-400">
            <span className="font-mono">{blob.data.name}</span>
            <span>{formatBytes(blob.data.size)}</span>
          </div>
          {blob.data.binary ? (
            <div className="rounded-xl border border-black/5 bg-white p-10 text-center text-sm text-neutral-400">
              Binary file not shown
            </div>
          ) : isMarkdown ? (
            <div className="rounded-xl border border-black/5 bg-white p-6 sm:p-8">
              <Markdown base={{ repo, ref: refName, path }}>{blob.data.content ?? ''}</Markdown>
            </div>
          ) : (
            <CodeView content={blob.data.content ?? ''} filename={blob.data.name} />
          )}
        </>
      )}

      {help && <KeyboardHelp rows={HELP} onClose={() => setHelp(false)} />}
    </div>
  )
}
