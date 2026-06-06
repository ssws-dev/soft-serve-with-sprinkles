import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

export default function Markdown({ children }: { children: string }) {
  return (
    <div className="prose prose-neutral max-w-none prose-a:text-raspberry prose-pre:bg-neutral-900 prose-pre:text-neutral-100 prose-img:rounded-lg">
      <ReactMarkdown remarkPlugins={[remarkGfm]}>{children}</ReactMarkdown>
    </div>
  )
}
