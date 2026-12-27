import { useQuery } from '@tanstack/react-query'
import { apiGet, repoUrl } from './api'
import { getToken } from './token'
import {
  blobSchema,
  checksSchema,
  commitDetailSchema,
  commitStatusesSchema,
  compareSchema,
  issuesSchema,
  issueThreadSchema,
  logSchema,
  readmeSchema,
  refsSchema,
  releasesSchema,
  reviewSchema,
  reviewsSchema,
  wikiSchema,
  instanceMetaSchema,
  wipDiffSchema,
  wipSchema,
  type Wip,
  type WipDiff,
  landingSchema,
  epicsSchema,
  epicTimelineSchema,
  repoMetaSchema,
  runArtifactsSchema,
  runLogSchema,
  reposSchema,
  treeSchema,
} from './schemas'

export function useRepos() {
  return useQuery({ queryKey: ['repos'], queryFn: () => apiGet('/repos', reposSchema) })
}

export function useRepo(repo: string) {
  return useQuery({
    queryKey: ['repo', repo],
    queryFn: () => apiGet(repoUrl(repo), repoMetaSchema),
    enabled: repo.length > 0,
  })
}

export function useRefs(repo: string) {
  return useQuery({
    queryKey: ['refs', repo],
    queryFn: () => apiGet(repoUrl(repo, '/refs'), refsSchema),
    enabled: repo.length > 0,
  })
}

export function useTree(repo: string, ref: string, path: string, enabled = true) {
  return useQuery({
    queryKey: ['tree', repo, ref, path],
    queryFn: () => apiGet(repoUrl(repo, '/tree', { ref, path }), treeSchema),
    enabled: enabled && repo.length > 0,
  })
}

export function useBlob(repo: string, ref: string, path: string, enabled = true) {
  return useQuery({
    queryKey: ['blob', repo, ref, path],
    queryFn: () => apiGet(repoUrl(repo, '/blob', { ref, path }), blobSchema),
    enabled: enabled && repo.length > 0 && path.length > 0,
  })
}

export function useLog(repo: string, ref: string, page: number, enabled = true) {
  return useQuery({
    queryKey: ['log', repo, ref, page],
    queryFn: () => apiGet(repoUrl(repo, '/log', { ref, page, per_page: 30 }), logSchema),
    enabled: enabled && repo.length > 0,
  })
}

export function useCommit(repo: string, sha: string, enabled = true) {
  return useQuery({
    queryKey: ['commit', repo, sha],
    queryFn: () => apiGet(repoUrl(repo, '/commit', { sha }), commitDetailSchema),
    enabled: enabled && repo.length > 0 && sha.length > 0,
  })
}

export function useCompare(repo: string, from: string, to: string) {
  return useQuery({
    queryKey: ['compare', repo, from, to],
    queryFn: () => apiGet(repoUrl(repo, '/compare', { from, to }), compareSchema),
    enabled: repo.length > 0 && from.length > 0 && to.length > 0,
  })
}

export function useIssues(repo: string, state: 'open' | 'closed' | 'all', enabled = true) {
  return useQuery({
    queryKey: ['issues', repo, state],
    queryFn: () => apiGet(repoUrl(repo, '/issues', { state }), issuesSchema),
    enabled: enabled && repo.length > 0,
  })
}

export function useWiki(repo: string, page: string, enabled = true) {
  return useQuery({
    queryKey: ['wiki', repo, page],
    queryFn: () => apiGet(repoUrl(repo, '/wiki', { page }), wikiSchema),
    enabled: enabled && repo.length > 0,
    retry: false, // no wiki branch is a normal, expected outcome
  })
}

export function useReviews(repo: string, state: 'open' | 'submitted' | 'all', enabled = true) {
  return useQuery({
    queryKey: ['reviews', repo, state],
    queryFn: () => apiGet(repoUrl(repo, '/reviews', { state }), reviewsSchema),
    enabled: enabled && repo.length > 0,
  })
}

export function useReview(repo: string, revision: string) {
  return useQuery({
    queryKey: ['review', repo, revision],
    queryFn: () => apiGet(repoUrl(repo, `/reviews/${revision}`), reviewSchema),
    enabled: repo.length > 0 && revision.length > 0,
    retry: false, // a 404 (commit without a review) is a normal, expected outcome
  })
}

// A pending check is only treated as running for so long. A run that was
// killed never reports again, and its status stays pending for good; pages
// should not keep asking about it, or call it running, forever.
const LIVE_FOR_MS = 6 * 60 * 60 * 1000

export function isLive(state: string, updatedAt: string): boolean {
  if (state !== 'pending') return false
  const at = new Date(updatedAt).getTime()
  return Number.isNaN(at) || Date.now() - at < LIVE_FOR_MS
}

export function useCommitStatuses(repo: string, sha: string) {
  return useQuery({
    queryKey: ['statuses', repo, sha],
    queryFn: () => apiGet(repoUrl(repo, '/statuses', { sha }), commitStatusesSchema),
    enabled: repo.length > 0 && sha.length > 0,
    // A commit whose checks are still running is asked about again, so the
    // glyph turns without a reload.
    refetchInterval: (query) =>
      query.state.data?.statuses.some((s) => isLive(s.state, s.updatedAt)) ? 5000 : false,
  })
}

// useChecks lists a repository's checks across its commits, newest first.
// A page with a check still running is asked for again.
export function useChecks(repo: string, page: number) {
  return useQuery({
    queryKey: ['checks', repo, page],
    queryFn: () => apiGet(repoUrl(repo, '/checks', { page, per_page: 30 }), checksSchema),
    enabled: repo.length > 0,
    refetchInterval: (query) =>
      query.state.data?.checks.some((c) => isLive(c.state, c.updatedAt)) ? 5000 : false,
  })
}

// useRunLog reads a status's CI run log, grouped into steps. While the run
// is in flight it asks again every few seconds; the answer carries the
// status's state, so it stops by itself when the run finishes.
export function useRunLog(repo: string, sha: string, context: string, enabled: boolean) {
  return useQuery({
    queryKey: ['run-log', repo, sha, context],
    queryFn: () =>
      apiGet(repoUrl(repo, `/statuses/${sha}/log`, { format: 'steps', context }), runLogSchema),
    enabled: enabled && repo.length > 0 && sha.length > 0,
    retry: false,
    refetchInterval: (query) =>
      query.state.data && isLive(query.state.data.state, query.state.data.updatedAt) ? 3000 : false,
  })
}

// useRunArtifacts lists the files a status's CI run uploaded. `live` is
// whether the run is still going: uploads land while it runs.
export function useRunArtifacts(repo: string, sha: string, context: string, live: boolean) {
  return useQuery({
    queryKey: ['run-artifacts', repo, sha, context],
    queryFn: () =>
      apiGet(repoUrl(repo, `/statuses/${sha}/artifacts`, { context }), runArtifactsSchema),
    enabled: repo.length > 0 && sha.length > 0,
    retry: false,
    refetchInterval: live ? 5000 : false,
  })
}

export function useReleases(repo: string, page: number) {
  return useQuery({
    queryKey: ['releases', repo, page],
    queryFn: () => apiGet(repoUrl(repo, '/releases', { page, per_page: 20 }), releasesSchema),
    enabled: repo.length > 0,
  })
}

export function useIssue(repo: string, id: string) {
  return useQuery({
    queryKey: ['issue', repo, id],
    queryFn: () => apiGet(repoUrl(repo, `/issues/${id}`), issueThreadSchema),
    enabled: repo.length > 0 && id.length > 0,
    retry: false, // a 404 (bad/stale id) is a normal, expected outcome
  })
}

export function useReadme(repo: string, ref: string) {
  return useQuery({
    queryKey: ['readme', repo, ref],
    queryFn: () => apiGet(repoUrl(repo, '/readme', { ref }), readmeSchema),
    enabled: repo.length > 0,
    retry: false, // a 404 (no README) is a normal, expected outcome
  })
}

export function useEpics(repo: string, enabled = true) {
  return useQuery({
    queryKey: ['epics', repo],
    queryFn: () => apiGet(repoUrl(repo, '/pipeline/epics'), epicsSchema),
    enabled: enabled && repo.length > 0,
  })
}

export function useEpicTimeline(repo: string, slug: string) {
  return useQuery({
    queryKey: ['epic', repo, slug],
    queryFn: () => apiGet(repoUrl(repo, `/pipeline/epics/${slug}`), epicTimelineSchema),
    enabled: repo.length > 0 && slug.length > 0,
    retry: false, // a 404 (stale slug) is a normal, expected outcome
  })
}

export function useInstanceMeta() {
  return useQuery({
    queryKey: ['instance-meta'],
    queryFn: () => apiGet('/meta', instanceMetaSchema),
    staleTime: Infinity,
  })
}

/** The tenant's landing page source; only fetched when meta says there is one. */
export function useLanding(enabled: boolean) {
  return useQuery({
    queryKey: ['landing'],
    queryFn: () => apiGet('/landing', landingSchema),
    enabled,
    retry: false, // a 404 (file or repo not there yet) is a normal, expected outcome
    staleTime: 5 * 60 * 1000,
  })
}

// useWip reads a repository's work in progress in Jujutsu from the jj
// companion service. It is asked only on a server that has one, and answers
// null where the repository has not been used with jj or the reader may not
// see it: the companion gives one 404 for all of those.
export function useWip(repo: string) {
  const meta = useInstanceMeta()
  const on = meta.data?.jj === true && !meta.data?.tenant && repo.length > 0
  return useQuery({
    queryKey: ['wip', repo],
    enabled: on,
    retry: false,
    // Asked again sooner while a run of one of the changes is under way.
    refetchInterval: (query) =>
      query.state.data?.users.some((u) =>
        u.stacks.some((s) =>
          s.commits.some(
            (c) => c.ci && isLive(c.ci.state, new Date(c.ci.updated_at * 1000).toISOString()),
          ),
        ),
      )
        ? 5000
        : 15000,
    queryFn: async (): Promise<Wip | null> => {
      const headers: Record<string, string> = { Accept: 'application/json' }
      const token = getToken()
      if (token) headers.Authorization = `token ${token}`
      const path = repo.split('/').map(encodeURIComponent).join('/')
      const res = await fetch(`/jj/v1/repos/${path}/wip`, { headers })
      if (!res.ok) return null
      return wipSchema.parse(await res.json())
    },
  })
}

// runWipCI asks the companion to run CI on one change in progress. It
// answers '' when the run was taken, and otherwise what to tell the reader.
export async function runWipCI(repo: string, id: string): Promise<string> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  const token = getToken()
  if (token) headers.Authorization = `token ${token}`
  const path = repo.split('/').map(encodeURIComponent).join('/')
  let res: Response
  try {
    res = await fetch(`/jj/v1/repos/${path}/wip/${encodeURIComponent(id)}/ci`, {
      method: 'POST',
      headers,
    })
  } catch {
    return 'The server could not be reached.'
  }
  if (res.ok) return ''
  if (res.status === 409) return 'A run of this change is already under way.'
  if (res.status === 502) return 'The CI runner did not take the run.'
  return 'This change cannot be run right now.'
}

// setWipAuto switches running a repository's changes by themselves on or
// off. It answers '' when that was done, and otherwise what to say.
export async function setWipAuto(repo: string, on: boolean): Promise<string> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Content-Type': 'application/json',
  }
  const token = getToken()
  if (token) headers.Authorization = `token ${token}`
  const path = repo.split('/').map(encodeURIComponent).join('/')
  try {
    const res = await fetch(`/jj/v1/repos/${path}/wip/auto`, {
      method: 'POST',
      headers,
      body: JSON.stringify({ on }),
    })
    return res.ok ? '' : 'That could not be changed right now.'
  } catch {
    return 'The server could not be reached.'
  }
}

// useWipDiff reads one change in progress with its diff. It answers null
// when the companion has no diff for it: the change is a few seconds old and
// not copied over yet, or it is conflicted.
export function useWipDiff(repo: string, id: string, enabled: boolean) {
  return useQuery({
    queryKey: ['wip-diff', repo, id],
    enabled: enabled && repo.length > 0 && id.length > 0,
    retry: false,
    queryFn: async (): Promise<WipDiff | null> => {
      const headers: Record<string, string> = { Accept: 'application/json' }
      const token = getToken()
      if (token) headers.Authorization = `token ${token}`
      const path = repo.split('/').map(encodeURIComponent).join('/')
      const res = await fetch(`/jj/v1/repos/${path}/wip/${encodeURIComponent(id)}`, { headers })
      if (!res.ok) return null
      return wipDiffSchema.parse(await res.json())
    },
  })
}
