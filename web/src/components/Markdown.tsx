import { useMemo } from 'react'
import ReactMarkdown from 'react-markdown'
import type { Components } from 'react-markdown'
import { Link } from 'react-router-dom'
import remarkGfm from 'remark-gfm'
import { type MarkdownBase, rawFileUrl, repoPageLink, resolveRepoPath } from '../lib/mdlinks'

// Same-origin absolute links ("/r/example/foo") stay inside the SPA instead
// of reloading the page; everything else is a plain anchor.
//
// With a base (the repository file being rendered), relative links go to
// that file in the repository browser and relative images are loaded from
// the repository, the way a README reads on any forge.
function componentsFor(base?: MarkdownBase): Components {
  return {
    a: ({ node: _node, href, children, ...rest }) => {
      const target = base && href ? resolveRepoPath(base, href) : null
      const to = target && base ? repoPageLink(base, target.path, target.hash) : href
      return to && to.startsWith('/') && !to.startsWith('//') ? (
        <Link to={to} {...rest}>
          {children}
        </Link>
      ) : (
        <a href={to} {...rest}>
          {children}
        </a>
      )
    },
    img: ({ node: _node, src, alt, ...rest }) => {
      const target = base && typeof src === 'string' ? resolveRepoPath(base, src) : null
      return (
        <img
          src={target && base ? rawFileUrl(base, target.path) : src}
          alt={alt ?? ''}
          loading="lazy"
          {...rest}
        />
      )
    },
  }
}

export default function Markdown({ children, base }: { children: string; base?: MarkdownBase }) {
  const components = useMemo(
    () => componentsFor(base),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [base?.repo, base?.ref, base?.path],
  )
  return (
    <div className="prose prose-neutral max-w-none prose-a:text-raspberry prose-pre:bg-neutral-900 prose-pre:text-neutral-100 prose-img:rounded-lg">
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={components}>
        {children}
      </ReactMarkdown>
    </div>
  )
}
