import { Highlight, themes } from 'prism-react-renderer'
import { useTheme } from '../lib/theme'
import { languageFor } from '../lib/lang'
import { cx } from './ui'

type Sign = ' ' | '+' | '-'

type Row =
  | { kind: 'meta'; text: string; header?: boolean }
  | { kind: 'hunk'; text: string }
  | { kind: 'code'; language: string | null; lines: { sign: Sign; text: string }[] }

// parseDiff turns a unified patch into rows: file/meta headers, hunk headers,
// and runs of code lines (grouped per file so each run can be highlighted in
// that file's language).
function parseDiff(patch: string): Row[] {
  const rows: Row[] = []
  let language: string | null = null
  let buf: { sign: Sign; text: string }[] = []
  const flush = () => {
    if (buf.length) {
      rows.push({ kind: 'code', language, lines: buf })
      buf = []
    }
  }

  for (const raw of patch.replace(/\n$/, '').split('\n')) {
    if (raw.startsWith('diff --git')) {
      flush()
      const m = raw.match(/ b\/(.*)$/)
      language = m ? languageFor(m[1]) : null
      rows.push({ kind: 'meta', text: raw, header: true })
    } else if (raw.startsWith('+++ ')) {
      flush()
      const l = languageFor(raw.slice(4).replace(/^b\//, ''))
      if (l) language = l
      rows.push({ kind: 'meta', text: raw })
    } else if (
      raw.startsWith('--- ') ||
      raw.startsWith('index ') ||
      raw.startsWith('new file') ||
      raw.startsWith('deleted file') ||
      raw.startsWith('rename ') ||
      raw.startsWith('similarity ') ||
      raw.startsWith('old mode') ||
      raw.startsWith('new mode') ||
      raw.startsWith('Binary files') ||
      raw.startsWith('\\')
    ) {
      flush()
      rows.push({ kind: 'meta', text: raw })
    } else if (raw.startsWith('@@')) {
      flush()
      rows.push({ kind: 'hunk', text: raw })
    } else if (raw.startsWith('+')) {
      buf.push({ sign: '+', text: raw.slice(1) })
    } else if (raw.startsWith('-')) {
      buf.push({ sign: '-', text: raw.slice(1) })
    } else {
      buf.push({ sign: ' ', text: raw.startsWith(' ') ? raw.slice(1) : raw })
    }
  }
  flush()
  return rows
}

const signCol = 'w-6 shrink-0 select-none text-center'

function CodeRows({
  language,
  lines,
}: {
  language: string | null
  lines: { sign: Sign; text: string }[]
}) {
  const { theme } = useTheme()
  const code = lines.map((l) => l.text).join('\n')
  return (
    <Highlight
      code={code}
      language={language ?? 'text'}
      theme={theme === 'dark' ? themes.gruvboxMaterialDark : themes.github}
    >
      {({ tokens, getTokenProps }) => (
        <>
          {tokens.map((lineTokens, i) => {
            const s = lines[i].sign
            return (
              <div
                key={i}
                className={cx(
                  'flex',
                  s === '+' && 'bg-pistachio/10',
                  s === '-' && 'bg-raspberry/10',
                )}
              >
                <span
                  className={cx(
                    signCol,
                    s === '+' ? 'text-green-700' : s === '-' ? 'text-red-700' : 'text-neutral-300',
                  )}
                >
                  {s === ' ' ? '' : s}
                </span>
                <span className="whitespace-pre pr-4">
                  {lineTokens.map((token, k) => (
                    <span key={k} {...getTokenProps({ token })} />
                  ))}
                </span>
              </div>
            )
          })}
        </>
      )}
    </Highlight>
  )
}

export default function DiffView({ patch }: { patch: string }) {
  const rows = parseDiff(patch)
  return (
    <div className="overflow-x-auto rounded-xl border border-black/5 bg-white py-1 font-mono text-[13px] leading-relaxed">
      {rows.map((row, i) => {
        if (row.kind === 'code') {
          return <CodeRows key={i} language={row.language} lines={row.lines} />
        }
        if (row.kind === 'hunk') {
          return (
            <div key={i} className="flex bg-blueberry/10 text-blueberry">
              <span className={signCol} />
              <span className="whitespace-pre pr-4">{row.text}</span>
            </div>
          )
        }
        return (
          <div
            key={i}
            className={cx(
              'flex',
              row.header ? 'bg-neutral-100 font-semibold text-neutral-700' : 'text-neutral-400',
            )}
          >
            <span className={signCol} />
            <span className="whitespace-pre pr-4">{row.text}</span>
          </div>
        )
      })}
    </div>
  )
}
