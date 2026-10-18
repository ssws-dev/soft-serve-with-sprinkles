import { skinSchema } from './schemas'
import type { Skin } from './schemas'
import { useInstanceMeta } from './queries'

// Per-instance skin: the wordmark, logo, favicon, and palette the server
// configures under `skin:`. In production the server inlines it into
// index.html as window.__SKIN__ so the first paint already wears it (the
// pre-paint script there applies the palette); the React side re-applies it
// here when the color mode toggles. The Vite dev server has no inline skin,
// so we fall back to GET /api/v1/meta, which carries the same object.

declare global {
  interface Window {
    __SKIN__?: unknown
  }
}

export const DEFAULT_TITLE = 'Soft Serve with Sprinkles'
export const DEFAULT_LOGO = '/sprinkles.svg'

/** The palette tokens index.css declares; the only variables a skin may set. */
export const SKIN_VARS = [
  '--color-cream',
  '--color-vanilla',
  '--color-raspberry',
  '--color-pistachio',
  '--color-blueberry',
] as const

let inlineCache: Skin | null | undefined

/** inlineSkin returns the server-inlined skin, or null when there is none. */
export function inlineSkin(): Skin | null {
  if (inlineCache !== undefined) return inlineCache
  const parsed = skinSchema.safeParse(typeof window === 'undefined' ? undefined : window.__SKIN__)
  inlineCache = parsed.success ? parsed.data : null
  return inlineCache
}

/** Test hook: forget the cached inline skin so a new window.__SKIN__ is read. */
export function resetInlineSkin() {
  inlineCache = undefined
}

/**
 * applyPalette sets the skin's variables for the given mode on <html>, and
 * clears any the skin does not set so toggling modes never leaves a stale
 * value behind. Inline styles beat both the @theme defaults and the
 * [data-theme='dark'] overrides in index.css, which is the whole trick.
 */
export function applyPalette(skin: Skin | null | undefined, mode: 'light' | 'dark') {
  const style = document.documentElement.style
  const pal = skin?.[mode] ?? {}
  for (const v of SKIN_VARS) {
    const value = pal[v]
    if (value) style.setProperty(v, value)
    else style.removeProperty(v)
  }
}

/** The font token index.css declares; a skin may replace the whole stack. */
export const FONT_VAR = '--font-sans'

/**
 * applyFont sets (or clears) the skin's font-family on <html>. Same trick as
 * the palette: an inline custom property beats the @theme default, and
 * Tailwind's preflight and `font-sans` both read it.
 */
export function applyFont(skin: Skin | null | undefined) {
  const style = document.documentElement.style
  if (skin?.font) style.setProperty(FONT_VAR, skin.font)
  else style.removeProperty(FONT_VAR)
}

/**
 * applyFontURL makes sure the skin's font stylesheet is linked exactly once
 * (the pre-paint script in index.html usually already did; the dev server
 * relies on this). A skin without one removes any link a previous skin added.
 */
export function applyFontURL(skin: Skin | null | undefined) {
  const links = Array.from(document.head.querySelectorAll<HTMLLinkElement>('link[data-skin-font]'))
  const href = skin?.font_url
  if (!href) {
    for (const l of links) l.remove()
    return
  }
  if (links.some((l) => l.getAttribute('href') === href)) return
  for (const l of links) l.remove()
  const link = document.createElement('link')
  link.rel = 'stylesheet'
  link.href = href
  link.dataset.skinFont = ''
  document.head.appendChild(link)
}

/** defaultTheme is the mode a visitor without a stored choice starts in. */
export function defaultTheme(skin: Skin | null | undefined): 'light' | 'dark' {
  if (skin?.theme === 'dark' || skin?.theme === 'light') return skin.theme
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

/** useSkin returns the active skin: the inlined one, else the one from /meta. */
export function useSkin(): Skin | null {
  const meta = useInstanceMeta()
  return inlineSkin() ?? meta.data?.skin ?? null
}
