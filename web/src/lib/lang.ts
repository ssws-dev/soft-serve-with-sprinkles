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

/** languageFor returns a Prism language id for a filename, or null if unknown. */
export function languageFor(filename: string): string | null {
  const base = (filename.split('/').pop() ?? '').toLowerCase()
  if (base === 'dockerfile') return 'docker'
  if (base === 'makefile') return 'makefile'
  const ext = base.includes('.') ? base.slice(base.lastIndexOf('.') + 1) : base
  return LANG_BY_EXT[ext] ?? null
}
