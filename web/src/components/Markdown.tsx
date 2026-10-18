import ReactMarkdown from 'react-markdown'
import type { Components } from 'react-markdown'
import { Link } from 'react-router-dom'
import remarkGfm from 'remark-gfm'

// Same-origin absolute links ("/r/example/foo") stay inside the SPA instead
// of reloading the page; everything else is a plain anchor.
const components: Components = {
  a: ({ node: _node, href, children, ...rest }) =>
    href && href.startsWith('/') && !href.startsWith('//') ? (
      <Link to={href} {...rest}>
        {children}
      </Link>
    ) : (
      <a href={href} {...rest}>
        {children}
      </a>
    ),
}

export default function Markdown({ children }: { children: string }) {
  return (
    <div className="prose prose-neutral max-w-none prose-a:text-raspberry prose-pre:bg-neutral-900 prose-pre:text-neutral-100 prose-img:rounded-lg">
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={components}>
        {children}
      </ReactMarkdown>
    </div>
  )
}
