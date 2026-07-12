import { Highlight, themes } from 'prism-react-renderer'
import { languageFor } from '../lib/lang'
import { useTheme } from '../lib/theme'

// Files larger than this render without highlighting to stay responsive.
const MAX_HIGHLIGHT = 200_000

const wrapper =
  'overflow-x-auto rounded-xl border border-black/5 bg-white font-mono text-[13px] leading-relaxed'
const gutter =
  'sticky left-0 w-12 shrink-0 select-none border-r border-black/5 bg-white px-3 text-right text-neutral-300'

export default function CodeView({ content, filename }: { content: string; filename: string }) {
  const { theme } = useTheme()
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
    <Highlight
      code={code}
      language={lang}
      theme={theme === 'dark' ? themes.gruvboxMaterialDark : themes.github}
    >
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
