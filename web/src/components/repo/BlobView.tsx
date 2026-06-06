import { useBlob } from '../../lib/queries'
import { ErrorState, formatBytes, Spinner } from '../ui'
import Breadcrumbs from './Breadcrumbs'
import CodeView from '../CodeView'
import Markdown from '../Markdown'

export default function BlobView({
  repo,
  refName,
  path,
}: {
  repo: string
  refName: string
  path: string
}) {
  const blob = useBlob(repo, refName, path)
  const isMarkdown = /\.(md|markdown)$/i.test(path)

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
              <Markdown>{blob.data.content ?? ''}</Markdown>
            </div>
          ) : (
            <CodeView content={blob.data.content ?? ''} />
          )}
        </>
      )}
    </div>
  )
}
