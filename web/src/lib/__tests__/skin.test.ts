import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { applyFont, defaultTheme, FONT_VAR, inlineSkin, resetInlineSkin } from '../skin'

describe('skin theme and font', () => {
  beforeEach(() => {
    window.matchMedia ??= (() =>
      ({
        matches: false,
        addEventListener() {},
        removeEventListener() {},
      }) as unknown as MediaQueryList) as never
    delete window.__SKIN__
    resetInlineSkin()
    document.documentElement.style.removeProperty(FONT_VAR)
  })
  afterEach(() => {
    delete window.__SKIN__
    resetInlineSkin()
  })

  it('starts in the skin theme when the visitor has not chosen', () => {
    expect(defaultTheme(null)).toBe('light') // matchMedia says light
    expect(defaultTheme({ theme: 'dark' })).toBe('dark')
    expect(defaultTheme({ theme: 'light' })).toBe('light')
  })

  it('reads theme and font from the inlined skin', () => {
    window.__SKIN__ = { title: 'natorinator', theme: 'dark', font: "'JetBrains Mono', monospace" }
    const skin = inlineSkin()
    expect(skin?.theme).toBe('dark')
    expect(defaultTheme(skin)).toBe('dark')
    applyFont(skin)
    expect(document.documentElement.style.getPropertyValue(FONT_VAR)).toBe(
      "'JetBrains Mono', monospace",
    )
  })

  it('clears the font when the skin has none', () => {
    applyFont({ font: 'monospace' })
    applyFont(null)
    expect(document.documentElement.style.getPropertyValue(FONT_VAR)).toBe('')
  })

  it('drops an unknown theme value instead of failing the whole skin', () => {
    window.__SKIN__ = { title: 'x', theme: 'sepia' }
    // zod rejects the enum, so the inline skin is null and /meta is used.
    expect(inlineSkin()).toBeNull()
  })
})
