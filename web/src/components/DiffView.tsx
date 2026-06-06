import { cx } from './ui'

function lineClass(line: string): string {
  if (line.startsWith('diff --git')) return 'bg-neutral-100 font-semibold text-neutral-800'
  if (line.startsWith('@@')) return 'bg-blueberry/10 text-blueberry'
  if (
    line.startsWith('+++') ||
    line.startsWith('---') ||
    line.startsWith('index ') ||
    line.startsWith('new file') ||
    line.startsWith('deleted file') ||
    line.startsWith('rename ') ||
    line.startsWith('similarity ')
  ) {
    return 'text-neutral-400'
  }
  if (line.startsWith('+')) return 'bg-pistachio/10 text-green-700'
  if (line.startsWith('-')) return 'bg-raspberry/10 text-red-700'
  return 'text-neutral-700'
}

export default function DiffView({ patch }: { patch: string }) {
  const lines = patch.replace(/\n$/, '').split('\n')
  return (
    <div className="overflow-x-auto rounded-xl border border-black/5 bg-white py-1 font-mono text-[13px] leading-relaxed">
      {lines.map((line, i) => (
        <div key={i} className={cx('whitespace-pre px-4', lineClass(line))}>
          {line || ' '}
        </div>
      ))}
    </div>
  )
}
