// Where a rendered Markdown file lives, so its relative links and images
// can be pointed at the right place: other files of the same repository at
// the same ref.
export interface MarkdownBase {
  repo: string
  ref?: string
  // Path of the Markdown file itself, e.g. "docs/install.md".
  path: string
}

// isRelative reports whether a link is a path relative to the file: no
// scheme, not protocol-relative, not rooted, not a bare fragment or query.
export function isRelative(href: string): boolean {
  return href !== '' && !/^([a-z][a-z0-9+.-]*:|\/|#|\?)/i.test(href)
}

// resolveRepoPath resolves href against the directory of base.path and
// returns the repository path and the fragment, or null when the link is
// not relative or climbs out of the repository.
export function resolveRepoPath(
  base: MarkdownBase,
  href: string,
): { path: string; hash: string } | null {
  if (!isRelative(href)) return null
  const hashAt = href.indexOf('#')
  const hash = hashAt === -1 ? '' : href.slice(hashAt)
  let rel = hashAt === -1 ? href : href.slice(0, hashAt)
  const q = rel.indexOf('?')
  if (q !== -1) rel = rel.slice(0, q)
  try {
    rel = decodeURIComponent(rel)
  } catch {
    // keep it as written
  }
  const parts = base.path.split('/').slice(0, -1)
  for (const seg of rel.split('/')) {
    if (seg === '' || seg === '.') continue
    if (seg === '..') {
      if (parts.length === 0) return null
      parts.pop()
    } else {
      parts.push(seg)
    }
  }
  return { path: parts.join('/'), hash }
}

// repoPageLink is the SPA address of a file or directory of a repository.
export function repoPageLink(base: MarkdownBase, path: string, hash = ''): string {
  const qs = new URLSearchParams()
  if (base.ref) qs.set('ref', base.ref)
  if (path) qs.set('path', path)
  const q = qs.toString()
  return `/r/${base.repo}${q ? `?${q}` : ''}${hash}`
}

// rawFileUrl is the address the server streams a file's bytes from.
export function rawFileUrl(base: MarkdownBase, path: string): string {
  const qs = new URLSearchParams()
  if (base.ref) qs.set('ref', base.ref)
  qs.set('path', path)
  return `/api/v1/repos/${base.repo}/raw?${qs.toString()}`
}
