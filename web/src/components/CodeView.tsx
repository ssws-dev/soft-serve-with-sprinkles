import { Highlight, themes } from 'prism-react-renderer'

// Map file extensions (and a few bare filenames) to Prism language ids.
// Unsupported ids fall back to plain rendering automatically.
const LANG_BY_EXT: Record<string, string> = {
  ts: 'typescript', tsx: 'tsx', mts: 'typescript', cts: 'typescript',
  js: 'javascript', jsx: 'jsx', mjs: 'javascript', cjs: 'javascript',
  go: 'go', py: 'python', rb: 'ruby', rs: 'rust', java: 'java',
  c: 'c', h: 'c', cpp: 'cpp', cc: 'cpp', cxx: 'cpp', hpp: 'cpp',
  cs: 'csharp', php: 'php', swift: 'swift', kt: 'kotlin', scala: 'scala',
  json: 'json', jsonc: 'json', yaml: 'yaml', yml: 'yaml', toml: 'toml',
  xml: 'markup', html: 'markup', htm: 'markup', svg: 'markup', vue: 'markup',
  css: 'css', scss: 'scss', sass: 'sass', less: 'less',
  sh: 'bash', bash: 'bash', zsh: 'bash',
  md: 'markdown', markdown: 'markdown', sql: 'sql',
  graphql: 'graphql', gql: 'graphql', lua: 'lua', diff: 'diff', patch: 'diff',
}

function languageFor(filename: string): string | null {
  const base = (filename.split('/').pop() ?? '').toLowerCase()
  if (base === 'dockerfile') return 'docker'
  if (base === 'makefile') return 'makefile'
  const ext = base.includes('.') ? base.slice(base.lastIndexOf('.') + 1) : base
  return LANG_BY_EXT[ext] ?? null
}

// Files larger than this render without highlighting to stay responsive.
const MAX_HIGHLIGHT = 200_000

const wrapper = 'overflow-x-auto rounded-xl border border-black/5 bg-white font-mono text-[13px] leading-relaxed'
const gutter =
  'sticky left-0 w-12 shrink-0 select-none border-r border-black/5 bg-white px-3 text-right text-neutral-300'

export default function CodeView({ content, filename }: { content: string; filename: string }) {
  const code = content.replace(/\n$/, '')
  const lang = languageFor(filename)

  if (!lang || code.length > MAX_HIGHLIGHT) {
    return (
      <div className={wrapper}>
        {code.split('\n').map((line, i) => (
          <div key={i} className="flex hover:bg-neutral-50">
            <span className={gutter}>{i + 1}</span>
            <span className="whitespace-pre px-4 text-neutral-800">{line || ' '}</span>
          </div>
        ))}
      </div>
    )
  }

  return (
    <Highlight code={code} language={lang} theme={themes.github}>
      {({ tokens, getTokenProps }) => (
        <div className={wrapper}>
          {tokens.map((line, i) => (
            <div key={i} className="flex hover:bg-neutral-50">
              <span className={gutter}>{i + 1}</span>
              <span className="whitespace-pre px-4">
                {line.map((token, key) => (
                  <span key={key} {...getTokenProps({ token })} />
                ))}
              </span>
            </div>
          ))}
        </div>
      )}
    </Highlight>
  )
}
