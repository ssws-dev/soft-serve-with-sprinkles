import { createContext, useContext, useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { applyFont, applyFontURL, applyPalette, defaultTheme, inlineSkin, useSkin } from './skin'

// Light/dark theme state. The palette itself lives in index.css as CSS
// variable overrides on [data-theme='dark']; this context only tracks which
// mode is active (for the toggle and for JS consumers like the syntax
// highlighter). index.html sets data-theme before first paint so there is no
// flash; we read that back as the initial state. A per-instance skin (see
// lib/skin.ts) overrides the palette tokens per mode on top of that.

type Theme = 'light' | 'dark'

function initialTheme(): Theme {
  const attr = document.documentElement.dataset.theme
  if (attr === 'dark' || attr === 'light') return attr
  try {
    const stored = localStorage.getItem('theme')
    if (stored === 'dark' || stored === 'light') return stored
  } catch {
    // private mode etc. — fall through to the skin / media query
  }
  return defaultTheme(inlineSkin())
}

const ThemeContext = createContext<{ theme: Theme; toggle: () => void }>({
  theme: 'light',
  toggle: () => {},
})

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setTheme] = useState<Theme>(initialTheme)
  const skin = useSkin()

  useEffect(() => {
    document.documentElement.dataset.theme = theme
    applyPalette(skin, theme)
    applyFont(skin)
    applyFontURL(skin)
  }, [theme, skin])

  const toggle = () =>
    setTheme((t) => {
      const next = t === 'dark' ? 'light' : 'dark'
      try {
        localStorage.setItem('theme', next)
      } catch {
        // persistence is best-effort
      }
      return next
    })

  return <ThemeContext.Provider value={{ theme, toggle }}>{children}</ThemeContext.Provider>
}

export function useTheme() {
  return useContext(ThemeContext)
}
