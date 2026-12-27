import { z } from 'zod'

export const repoMetaSchema = z.object({
  name: z.string(),
  projectName: z.string(),
  description: z.string(),
  private: z.boolean(),
  mirror: z.boolean(),
  updatedAt: z.string(),
  defaultBranch: z.string().optional(),
})
export type RepoMeta = z.infer<typeof repoMetaSchema>

export const reposSchema = z.object({ repos: z.array(repoMetaSchema) })

export const refInfoSchema = z.object({
  name: z.string(),
  ref: z.string(),
  sha: z.string(),
})
export type RefInfo = z.infer<typeof refInfoSchema>

export const refsSchema = z.object({
  branches: z.array(refInfoSchema),
  tags: z.array(refInfoSchema),
})

const signatureSchema = z.object({
  name: z.string(),
  email: z.string(),
  when: z.string(),
})

export const signatureMetaSchema = z.object({
  present: z.boolean(),
  verified: z.boolean(),
  signer: z.string().optional(),
})
export type SignatureMeta = z.infer<typeof signatureMetaSchema>

export const commitMetaSchema = z.object({
  sha: z.string(),
  shortSha: z.string(),
  author: signatureSchema,
  committer: signatureSchema,
  message: z.string(),
  summary: z.string(),
  when: z.string(),
  signature: signatureMetaSchema.nullish(),
  machineWritten: z.boolean().optional(),
  // The Jujutsu change this commit is a version of, when it was made with jj.
  changeId: z.string().optional(),
})
export type CommitMeta = z.infer<typeof commitMetaSchema>

// --- forge pipeline provenance (refs/notes/pipeline/* and refs/pipeline/*) ---
// All three payload kinds carry a `schema` version and an optional `raw`: when
// the server can't decode a payload's schema it degrades to raw JSON rather
// than failing, so the UI must always tolerate a raw-only object.

export const gateSeatSchema = z.object({
  provider: z.string(),
  approve: z.boolean().nullable(),
  reason: z.string().optional(),
})
export type GateSeat = z.infer<typeof gateSeatSchema>

export const gateVerdictSchema = z.object({
  schema: z.number(),
  commit: z.string().optional(),
  epicSlug: z.string().optional(),
  restatedGoal: z.string().optional(),
  approved: z.boolean().optional().default(false),
  strategy: z.string().optional(),
  attempted: z.number().optional().default(0),
  approvals: z.number().optional().default(0),
  providers: z.array(z.string()).optional(),
  blockers: z.array(z.string()).optional(),
  reason: z.string().optional(),
  seats: z.array(gateSeatSchema).optional(),
  timestamp: z.string().optional(),
  raw: z.string().optional(),
})
export type GateVerdict = z.infer<typeof gateVerdictSchema>

export const provenanceSchema = z.object({
  schema: z.number(),
  kind: z.string().optional(),
  leaf: z.string().optional(),
  commit: z.string().optional(),
  externalRef: z.string().optional(),
  project: z.string().optional(),
  modelTier: z.string().optional(),
  taskType: z.string().optional(),
  complexity: z.string().optional(),
  requiresTests: z.string().optional(),
  specSha256: z.string().optional(),
  changedFiles: z.array(z.string()).optional(),
  durationS: z.number().optional(),
  wave: z.number().optional().default(0),
  timestamp: z.string().optional(),
  raw: z.string().optional(),
})
export type Provenance = z.infer<typeof provenanceSchema>

export const epicSchema = z.object({
  slug: z.string(),
  tip: z.string(),
  waves: z.number(),
  updatedAt: z.string(),
  restatedGoal: z.string().optional(),
  approved: z.boolean().nullish(),
})
export type Epic = z.infer<typeof epicSchema>

export const epicsSchema = z.object({ epics: z.array(epicSchema) })

// The per-wave outcome tally (forge's WaveReport), present on wave commits whose
// wave-NNNN.json snapshot was readable.
export const waveStatsSchema = z.object({
  landed: z.number(),
  failed: z.number(),
  findings: z.number(),
})
export type WaveStats = z.infer<typeof waveStatsSchema>

export const waveSchema = z.object({
  sha: z.string(),
  shortSha: z.string(),
  message: z.string(),
  when: z.string(),
  // "framing" = the human-authorized epic-start commit; "wave" = a checkpoint.
  kind: z.enum(['framing', 'wave']).optional(),
  number: z.number().optional(),
  report: waveStatsSchema.nullish(),
})
export type Wave = z.infer<typeof waveSchema>

// Journal events are heterogeneous and versionless; keep them as open records
// so an unknown `event` kind still renders (as raw JSON).
export const journalEventSchema = z.record(z.string(), z.unknown())
export type JournalEvent = z.infer<typeof journalEventSchema>

export const epicTimelineSchema = z.object({
  slug: z.string(),
  tip: z.string(),
  restatedGoal: z.string().optional(),
  goalAsStated: z.string().optional(),
  rescoped: z.boolean().optional().default(false),
  approved: z.boolean().nullish(),
  gate: gateVerdictSchema.nullish(),
  waves: z.array(waveSchema),
  journal: z.array(journalEventSchema),
  // Leaf provenance for each landed leaf, keyed by leaf TITLE (the journal's
  // commit_id is the VCS's own id — a jj change id in jj repos — so the leaf
  // title, written into both journal and note, is the stable join key). Each
  // entry carries `commit`: the real git sha to link to.
  provenance: z.record(z.string(), provenanceSchema).nullish(),
})
export type EpicTimeline = z.infer<typeof epicTimelineSchema>

export const logSchema = z.object({
  ref: z.string(),
  page: z.number(),
  perPage: z.number(),
  total: z.number(),
  commits: z.array(commitMetaSchema),
})

export const treeEntrySchema = z.object({
  name: z.string(),
  path: z.string(),
  type: z.enum(['dir', 'file', 'symlink']),
  size: z.number(),
})
export type TreeEntry = z.infer<typeof treeEntrySchema>

export const treeSchema = z.object({
  ref: z.string(),
  path: z.string(),
  entries: z.array(treeEntrySchema),
})

export const blobSchema = z.object({
  ref: z.string(),
  path: z.string(),
  name: z.string(),
  size: z.number(),
  binary: z.boolean(),
  content: z.string().optional(),
})
export type Blob = z.infer<typeof blobSchema>

export const diffFileSchema = z.object({
  name: z.string(),
  oldName: z.string().optional(),
  additions: z.number(),
  deletions: z.number(),
  binary: z.boolean(),
  status: z.string(),
})
export type DiffFile = z.infer<typeof diffFileSchema>

export const commitDetailSchema = z.object({
  commit: commitMetaSchema,
  stats: z.object({
    files: z.number(),
    additions: z.number(),
    deletions: z.number(),
  }),
  files: z.array(diffFileSchema),
  patch: z.string(),
  gate: gateVerdictSchema.nullish(),
  provenance: provenanceSchema.nullish(),
})
export type CommitDetail = z.infer<typeof commitDetailSchema>

export const readmeSchema = z.object({
  path: z.string(),
  content: z.string(),
})

export const issueStateSchema = z.enum(['open', 'closed'])

export const issueListItemSchema = z.object({
  id: z.string(),
  shortId: z.string(),
  title: z.string(),
  state: issueStateSchema,
  author: z.string(),
  labels: z.array(z.string()),
  createdAt: z.string(),
  lastEdited: z.string(),
  commentCount: z.number(),
})
export type IssueListItem = z.infer<typeof issueListItemSchema>

export const issuesSchema = z.object({
  state: z.string(),
  open: z.number(),
  closed: z.number(),
  issues: z.array(issueListItemSchema),
})

export const commitStatusStateSchema = z.enum(['pending', 'success', 'failure', 'error'])
export type CommitStatusState = z.infer<typeof commitStatusStateSchema>

export const commitStatusSchema = z.object({
  context: z.string(),
  state: commitStatusStateSchema,
  description: z.string(),
  targetUrl: z.string(),
  // The server can fetch this status's CI run log (see runLogSchema).
  hasLog: z.boolean().optional().default(false),
  createdAt: z.string(),
  updatedAt: z.string(),
})
export type CommitStatus = z.infer<typeof commitStatusSchema>

// A repository's history of checks: every commit's statuses, newest first.
export const checkSchema = commitStatusSchema.extend({
  sha: z.string(),
  shortSha: z.string(),
  summary: z.string(),
})
export type Check = z.infer<typeof checkSchema>

export const checksSchema = z.object({
  checks: z.array(checkSchema),
  page: z.number(),
  hasMore: z.boolean(),
})

// A CI run's log, grouped into jobs and steps by the server. A line is a
// list of styled spans; fg/bg are indices into the 16-colour ANSI palette.
const logSpanSchema = z.object({
  t: z.string(),
  fg: z.number().int().min(0).max(15).optional(),
  bg: z.number().int().min(0).max(15).optional(),
  b: z.boolean().optional(),
})
// An empty line arrives as null (no spans), and so does an empty list.
const logLineSchema = z
  .array(logSpanSchema)
  .nullable()
  .transform((v) => v ?? [])
const logLinesSchema = z
  .array(logLineSchema)
  .nullable()
  .transform((v) => v ?? [])
export type LogLine = z.infer<typeof logLineSchema>

const logStepStatusSchema = z.enum(['success', 'failure', ''])
const logStepSchema = z.object({
  name: z.string(),
  status: logStepStatusSchema,
  duration: z.string().optional(),
  lines: logLinesSchema,
})
export type LogStep = z.infer<typeof logStepSchema>

const logJobSchema = z.object({
  workflow: z.string(),
  id: z.string(),
  status: logStepStatusSchema,
  info: logLinesSchema,
  steps: z
    .array(logStepSchema)
    .nullable()
    .transform((v) => v ?? []),
})
export type LogJob = z.infer<typeof logJobSchema>

export const runLogSchema = z.object({
  context: z.string(),
  state: commitStatusStateSchema,
  updatedAt: z.string().optional().default(''),
  truncated: z.boolean(),
  log: z.object({
    preamble: logLinesSchema,
    jobs: z
      .array(logJobSchema)
      .nullable()
      .transform((v) => v ?? []),
    epilogue: logLinesSchema,
  }),
})
export type RunLog = z.infer<typeof runLogSchema>

export const commitStatusesSchema = z.object({
  sha: z.string(),
  overall: z.union([commitStatusStateSchema, z.literal('')]),
  statuses: z.array(commitStatusSchema),
})

export const wikiSchema = z.object({
  pages: z.array(z.string()),
  page: z.string(),
  markdown: z.string(),
})
export type Wiki = z.infer<typeof wikiSchema>

export const reviewStateSchema = z.enum(['open', 'submitted'])

export const reviewCommentSchema = z.object({
  author: z.string(),
  body: z.string(),
  createdAt: z.string(),
  depth: z.number(),
  location: z.string().optional(),
  resolved: z.boolean().nullish(),
})
export type ReviewComment = z.infer<typeof reviewCommentSchema>

export const reviewSchema = z.object({
  revision: z.string(),
  shortRevision: z.string(),
  summary: z.string(),
  description: z.string(),
  requester: z.string(),
  reviewers: z.array(z.string()).optional(),
  reviewRef: z.string(),
  targetRef: z.string(),
  state: reviewStateSchema,
  verdict: z.union([z.enum(['approved', 'rejected']), z.literal('')]),
  createdAt: z.string(),
  commentCount: z.number(),
  comments: z.array(reviewCommentSchema).optional(),
})
export type Review = z.infer<typeof reviewSchema>

export const reviewsSchema = z.object({
  state: z.string(),
  open: z.number(),
  submitted: z.number(),
  reviews: z.array(reviewSchema),
})

const compareSideSchema = z.object({
  ref: z.string(),
  sha: z.string(),
})

export const compareSchema = z.object({
  from: compareSideSchema,
  to: compareSideSchema,
  mergeBase: z.string(),
  totalCommits: z.number(),
  commits: z.array(commitMetaSchema),
  truncatedCommits: z.boolean(),
  stats: z.object({
    files: z.number(),
    additions: z.number(),
    deletions: z.number(),
  }),
  files: z.array(diffFileSchema),
  patch: z.string(),
  truncated: z.boolean(),
})
export type Compare = z.infer<typeof compareSchema>

export const releaseAssetSchema = z.object({
  name: z.string(),
  size: z.number(),
})
export type ReleaseAsset = z.infer<typeof releaseAssetSchema>

export const releaseSchema = z.object({
  tag: z.string(),
  name: z.string(),
  notes: z.string().nullable(),
  annotated: z.boolean(),
  tagger: signatureSchema.optional(),
  date: z.string(),
  targetSha: z.string(),
  assets: z.array(releaseAssetSchema).default([]),
  signature: signatureMetaSchema.nullish(),
})
export type Release = z.infer<typeof releaseSchema>

export const releasesSchema = z.object({
  page: z.number(),
  perPage: z.number(),
  total: z.number(),
  releases: z.array(releaseSchema),
})

export const issueCommentSchema = z.object({
  author: z.string(),
  body: z.string(),
  createdAt: z.string(),
  edited: z.boolean(),
})
export type IssueComment = z.infer<typeof issueCommentSchema>

export const issueThreadSchema = issueListItemSchema.extend({
  comments: z.array(issueCommentSchema),
})
export type IssueThread = z.infer<typeof issueThreadSchema>

export const userSchema = z.object({
  authenticated: z.boolean(),
  username: z.string().optional(),
  admin: z.boolean().optional(),
  invalid: z.boolean().optional(),
})
export type CurrentUser = z.infer<typeof userSchema>

/** One color mode of a skin: CSS custom property name → hex color. */
const paletteSchema = z.record(z.string(), z.string())

/**
 * The per-instance skin (config `skin:`). All fields optional; an empty
 * object is the stock Soft Serve with Sprinkles look.
 */
export const skinSchema = z.object({
  title: z.string().optional(),
  logo: z.string().optional(),
  favicon: z.string().optional(),
  light: paletteSchema.optional(),
  dark: paletteSchema.optional(),
  // First-visit color mode and a CSS font-family list for the whole UI.
  theme: z.enum(['light', 'dark']).optional(),
  font: z.string().optional(),
  font_url: z.string().optional(),
})
export type Skin = z.infer<typeof skinSchema>

/**
 * The white-label tenant a request landed on (config `tenants:`): the host
 * that matched and the repo-name prefix this host is scoped to. Absent on the
 * bare instance.
 */
export const tenantSchema = z.object({
  host: z.string(),
  prefix: z.string(),
  // Present when the tenant has a landing page to fetch from /landing.
  landing: z.object({ hide_repos: z.boolean() }).optional(),
})
export type Tenant = z.infer<typeof tenantSchema>

export const instanceMetaSchema = z.object({
  name: z.string(),
  // Optional so a pre-skin server (or a hand-written mock) still parses.
  skin: skinSchema.optional(),
  tenant: tenantSchema.optional(),
  // True when the server fronts a Jujutsu companion service.
  jj: z.boolean().optional(),
})
export type InstanceMeta = z.infer<typeof instanceMetaSchema>

export const landingSchema = z.object({
  repo: z.string(),
  ref: z.string(),
  path: z.string(),
  content: z.string(),
})
export type Landing = z.infer<typeof landingSchema>

// The files a CI run's workflows uploaded, as the server lists them.
export const runArtifactsSchema = z.object({
  context: z.string(),
  artifacts: z.array(z.object({ name: z.string(), size: z.number() })),
})

// Work in progress in Jujutsu: what each user of the repository has that is
// not on any branch yet. Served by the optional jj companion service.
// The last CI run asked for on a change in progress. The companion keeps
// it: the forge has no status for a commit that is on no branch.
export const wipCISchema = z.object({
  state: commitStatusStateSchema,
  description: z.string().optional(),
  target_url: z.string().optional(),
  updated_at: z.number(),
  by: z.string().optional(),
  // Set when the run was of an earlier version of the change: the commit
  // that was run. The version shown has not been run itself.
  commit: z.string().optional(),
})
export type WipCI = z.infer<typeof wipCISchema>

// The newest site a run of the change built. The address opens for whoever
// has it until it expires, so it is also the link to send somebody.
export const wipPreviewSchema = z.object({
  url: z.string(),
  commit: z.string(),
  current: z.boolean(),
  updated_at: z.number(),
  expires: z.number(),
})
export type WipPreview = z.infer<typeof wipPreviewSchema>

export const wipCommitSchema = z.object({
  id: z.string(),
  change_id: z.string(),
  subject: z.string(),
  author: z.string(),
  when: z.number(),
  conflict: z.boolean().optional(),
  empty: z.boolean().optional(),
  working_copy: z.array(z.string()).nullish(),
  bookmarks: z.array(z.string()).nullish(),
  ci: wipCISchema.optional(),
  preview: wipPreviewSchema.optional(),
})
export type WipCommit = z.infer<typeof wipCommitSchema>

export const wipStackSchema = z.object({
  commits: z.array(wipCommitSchema),
  base: z.string().optional(),
  base_branches: z.array(z.string()).nullish(),
  more: z.boolean().optional(),
})
export type WipStack = z.infer<typeof wipStackSchema>

export const wipUserSchema = z.object({
  user: z.string(),
  settling: z.boolean().optional(),
  stacks: z.array(wipStackSchema),
  bookmarks: z.array(
    z.object({ name: z.string(), target: z.string().optional(), state: z.string() }),
  ),
})
export type WipUser = z.infer<typeof wipUserSchema>

// ci says whether this server can run a change in progress at all.
export const wipSchema = z.object({
  users: z.array(wipUserSchema),
  ci: z.boolean().optional(),
  // Whether this repository's changes are run without anybody asking.
  auto: z.boolean().optional(),
})
export type Wip = z.infer<typeof wipSchema>

// One change in progress with its diff against its parent. The stats, files
// and patch fields are the ones the commit API gives, so the same viewer
// shows them.
export const wipDiffSchema = z.object({
  id: z.string(),
  change_id: z.string().optional(),
  description: z.string(),
  author: z.string(),
  when: z.number(),
  stats: z.object({ files: z.number(), additions: z.number(), deletions: z.number() }),
  files: z.array(diffFileSchema),
  patch: z.string(),
  truncated: z.boolean().optional(),
})
export type WipDiff = z.infer<typeof wipDiffSchema>
