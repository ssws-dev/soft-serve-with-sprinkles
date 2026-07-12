import { useWiki } from '../../lib/queries'
import { CopyButton, cx, Empty, ErrorState, Spinner } from '../ui'
import Markdown from '../Markdown'

// WikiView renders the repo's wiki branch read-only: markdown pages, Home.md
// as the index. Editing is a git push to the wiki branch.
export default function WikiView({
  repo,
  page,
  sshUrl,
  onNavigate,
}: {
  repo: string
  page: string
  sshUrl: string
  onNavigate: (page: string) => void
}) {
  const wiki = useWiki(repo, page)
  const cloneCmd = `git clone -b wiki ${sshUrl}`

  return (
    <div className="space-y-4">
      {wiki.isLoading && <Spinner />}
      {wiki.error && <ErrorState message={(wiki.error as Error).message} />}

      {wiki.data && wiki.data.pages.length === 0 && (
        <Empty>
          <p>The wiki branch has no pages yet.</p>
          <p className="mt-2">
            Add markdown files —{' '}
            <code className="rounded bg-neutral-100 px-1.5 py-0.5">Home.md</code> is the index — and
            push to the <code className="rounded bg-neutral-100 px-1.5 py-0.5">wiki</code> branch.
          </p>
        </Empty>
      )}

      {wiki.data && wiki.data.pages.length > 0 && (
        <div className="flex flex-col gap-4 sm:flex-row">
          <nav className="shrink-0 sm:w-48">
            <ul className="space-y-0.5">
              {wiki.data.pages.map((name) => (
                <li key={name}>
                  <button
                    type="button"
                    onClick={() => onNavigate(name)}
                    className={cx(
                      'w-full rounded-lg px-3 py-1.5 text-left text-sm transition',
                      name === wiki.data.page
                        ? 'bg-raspberry/10 font-medium text-raspberry'
                        : 'text-neutral-600 hover:bg-neutral-100',
                    )}
                  >
                    {name}
                  </button>
                </li>
              ))}
            </ul>
          </nav>
          <div className="min-w-0 flex-1 rounded-xl border border-black/5 bg-white px-6 py-5 text-sm">
            <Markdown>{wiki.data.markdown}</Markdown>
          </div>
        </div>
      )}

      {wiki.data && (
        <div className="flex flex-wrap items-center gap-2 rounded-xl border border-dashed border-black/10 px-4 py-3 text-xs text-neutral-500">
          <span>Edit from your terminal:</span>
          <code className="rounded bg-neutral-100 px-2 py-1 text-neutral-600">{cloneCmd}</code>
          <CopyButton value={cloneCmd} />
          <span>edit markdown, push.</span>
        </div>
      )}
    </div>
  )
}
