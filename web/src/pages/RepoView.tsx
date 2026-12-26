import { Link, useParams, useSearchParams } from 'react-router-dom'
import Layout from '../components/Layout'
import { useChecks, useEpics, useRefs, useRepo, useWip } from '../lib/queries'
import { CopyButton, cx, ErrorState, Spinner } from '../components/ui'
import RefSelect from '../components/repo/RefSelect'
import FileBrowser from '../components/repo/FileBrowser'
import BlobView from '../components/repo/BlobView'
import CommitList from '../components/repo/CommitList'
import CommitView from '../components/repo/CommitView'
import IssuesList from '../components/repo/IssuesList'
import IssueThread from '../components/repo/IssueThread'
import ReleasesList from '../components/repo/ReleasesList'
import CompareView from '../components/repo/CompareView'
import WorkInProgress from '../components/repo/WorkInProgress'
import ChecksList from '../components/repo/ChecksList'
import WikiView from '../components/repo/WikiView'
import PipelineEpics from '../components/repo/PipelineEpics'
import EpicTimeline from '../components/repo/EpicTimeline'

export default function RepoView() {
  const params = useParams()
  const repo = params['*'] ?? ''
  const [sp, setSp] = useSearchParams()
  const repoQuery = useRepo(repo)

  const defaultBranch = repoQuery.data?.defaultBranch ?? 'main'
  const refName = sp.get('ref') || defaultBranch
  const path = sp.get('path') ?? ''
  const blob = sp.get('blob') ?? ''
  const sha = sp.get('sha') ?? ''
  const onCommitsTab = sha !== '' || sp.get('tab') === 'commits'
  const onIssuesTab = sp.get('tab') === 'issues'
  const onReleasesTab = sp.get('tab') === 'releases'
  const onCompareTab = sp.get('tab') === 'compare'
  const issueId = sp.get('issue') ?? ''
  const compareFrom = sp.get('from') || defaultBranch
  const compareTo = sp.get('to') || refName
  const refsQuery = useRefs(repo)
  const hasWiki = (refsQuery.data?.branches ?? []).some((b) => b.name === 'wiki')
  const onWikiTab = sp.get('tab') === 'wiki'
  const wikiPage = sp.get('page') ?? ''
  const epicsQuery = useEpics(repo)
  const hasPipeline = (epicsQuery.data?.epics ?? []).length > 0
  const onPipelineTab = sp.get('tab') === 'pipeline'
  const epicSlug = sp.get('epic') ?? ''
  // The CI tab appears once a repository has had a check reported.
  const checksQuery = useChecks(repo, 1)
  const onCiTab = sp.get('tab') === 'ci'
  const hasChecks = (checksQuery.data?.checks ?? []).length > 0 || onCiTab
  // The In progress tab appears for a repository somebody uses with Jujutsu,
  // on a server that has the jj companion service.
  const wipQuery = useWip(repo)
  const onWipTab = sp.get('tab') === 'wip'
  const hasWip = wipQuery.data != null

  const navigate = (updates: Record<string, string | null>) => {
    const next = new URLSearchParams(sp)
    for (const [k, v] of Object.entries(updates)) {
      if (v === null || v === '') next.delete(k)
      else next.set(k, v)
    }
    setSp(next)
  }

  const host = window.location.hostname || 'localhost'
  const sshUrl = `ssh://${host}:23231/${repo}`
  const httpUrl = `${window.location.origin}/${repo}`

  const tabClass = (active: boolean) =>
    cx(
      'border-b-2 px-4 py-2 text-sm font-medium transition',
      active
        ? 'border-raspberry text-neutral-900'
        : 'border-transparent text-neutral-500 hover:text-neutral-800',
    )

  return (
    <Layout>
      {repoQuery.isLoading && <Spinner />}
      {repoQuery.error && <ErrorState message={(repoQuery.error as Error).message} />}

      {repoQuery.data && (
        <div className="space-y-6">
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <h1 className="text-xl font-bold tracking-tight text-neutral-900">
                  {repoQuery.data.projectName || (repo.split('/').pop() ?? repo)}
                </h1>
                <p className="font-mono text-xs text-neutral-400">{repo}</p>
              </div>
              <RefSelect
                repo={repo}
                refName={refName}
                onChange={(ref) => navigate({ ref, path: null, blob: null, sha: null })}
              />
            </div>
            {repoQuery.data.description && (
              <p className="text-sm text-neutral-600">{repoQuery.data.description}</p>
            )}
            <div className="flex flex-col gap-2 text-xs sm:flex-row sm:items-center sm:gap-4">
              <div className="flex items-center gap-2">
                <span className="w-9 shrink-0 text-neutral-400">SSH</span>
                <code className="truncate rounded bg-neutral-100 px-2 py-1 text-neutral-600">
                  {sshUrl}
                </code>
                <CopyButton value={sshUrl} />
              </div>
              <div className="flex items-center gap-2">
                <span className="w-9 shrink-0 text-neutral-400">HTTP</span>
                <code className="truncate rounded bg-neutral-100 px-2 py-1 text-neutral-600">
                  {httpUrl}
                </code>
                <CopyButton value={httpUrl} />
              </div>
            </div>
          </div>

          <div className="flex gap-1 border-b border-black/5">
            <button
              type="button"
              onClick={() =>
                navigate({ tab: null, sha: null, blob: null, path: null, issue: null, epic: null })
              }
              className={tabClass(
                !onCommitsTab &&
                  !onIssuesTab &&
                  !onReleasesTab &&
                  !onWikiTab &&
                  !onCompareTab &&
                  !onCiTab &&
                  !onWipTab &&
                  !onPipelineTab,
              )}
            >
              Files
            </button>
            <button
              type="button"
              onClick={() =>
                navigate({ tab: 'commits', sha: null, blob: null, path: null, issue: null })
              }
              className={tabClass(onCommitsTab)}
            >
              Commits
            </button>
            <button
              type="button"
              onClick={() =>
                navigate({ tab: 'issues', sha: null, blob: null, path: null, issue: null })
              }
              className={tabClass(onIssuesTab)}
            >
              Issues
            </button>
            <button
              type="button"
              onClick={() =>
                navigate({ tab: 'releases', sha: null, blob: null, path: null, issue: null })
              }
              className={tabClass(onReleasesTab)}
            >
              Releases
            </button>
            {hasChecks && (
              <button
                type="button"
                onClick={() =>
                  navigate({
                    tab: 'ci',
                    sha: null,
                    blob: null,
                    path: null,
                    issue: null,
                    epic: null,
                  })
                }
                className={tabClass(onCiTab)}
              >
                CI
              </button>
            )}
            {hasWip && (
              <button
                type="button"
                onClick={() =>
                  navigate({
                    tab: 'wip',
                    sha: null,
                    blob: null,
                    path: null,
                    issue: null,
                    epic: null,
                  })
                }
                className={tabClass(onWipTab)}
              >
                In progress
              </button>
            )}
            {hasWiki && (
              <button
                type="button"
                onClick={() =>
                  navigate({
                    tab: 'wiki',
                    sha: null,
                    blob: null,
                    path: null,
                    issue: null,
                    epic: null,
                  })
                }
                className={tabClass(onWikiTab)}
              >
                Wiki
              </button>
            )}
            {hasPipeline && (
              <button
                type="button"
                onClick={() =>
                  navigate({
                    tab: 'pipeline',
                    sha: null,
                    blob: null,
                    path: null,
                    issue: null,
                    epic: null,
                  })
                }
                className={tabClass(onPipelineTab)}
              >
                Pipeline
              </button>
            )}
            <button
              type="button"
              onClick={() =>
                navigate({
                  tab: 'compare',
                  sha: null,
                  blob: null,
                  path: null,
                  issue: null,
                  epic: null,
                })
              }
              className={tabClass(onCompareTab)}
            >
              Compare
            </button>
          </div>

          {onWikiTab ? (
            <WikiView
              repo={repo}
              page={wikiPage}
              sshUrl={sshUrl}
              onNavigate={(page) => navigate({ page })}
            />
          ) : onPipelineTab && epicSlug ? (
            <EpicTimeline
              repo={repo}
              slug={epicSlug}
              onBack={() => navigate({ epic: null })}
              onOpenCommit={(sha) => navigate({ tab: 'commits', sha, epic: null })}
            />
          ) : onPipelineTab ? (
            <PipelineEpics repo={repo} onOpen={(slug) => navigate({ epic: slug })} />
          ) : onWipTab ? (
            <WorkInProgress repo={repo} onOpenCommit={(sha) => navigate({ tab: 'commits', sha })} />
          ) : onCiTab ? (
            <ChecksList repo={repo} onOpenCommit={(sha) => navigate({ tab: 'commits', sha })} />
          ) : onCompareTab ? (
            <CompareView
              repo={repo}
              from={compareFrom}
              to={compareTo}
              onChange={(from, to) => navigate({ from, to })}
            />
          ) : onReleasesTab ? (
            <ReleasesList repo={repo} />
          ) : onIssuesTab && issueId ? (
            <div className="space-y-3">
              <button
                type="button"
                onClick={() => navigate({ issue: null })}
                className="inline-block text-sm text-neutral-500 hover:text-raspberry"
              >
                ← all issues
              </button>
              <IssueThread repo={repo} id={issueId} />
            </div>
          ) : onIssuesTab ? (
            <IssuesList repo={repo} refName={refName} />
          ) : sha ? (
            <div className="space-y-3">
              <Link
                to={`/r/${repo}?${new URLSearchParams({ ref: refName, tab: 'commits' }).toString()}`}
                className="inline-block text-sm text-neutral-500 hover:text-raspberry"
              >
                ← all commits
              </Link>
              <CommitView repo={repo} refName={refName} sha={sha} />
            </div>
          ) : onCommitsTab ? (
            <CommitList repo={repo} refName={refName} />
          ) : blob ? (
            <BlobView repo={repo} refName={refName} path={blob} />
          ) : (
            <FileBrowser repo={repo} refName={refName} path={path} />
          )}
        </div>
      )}
    </Layout>
  )
}
