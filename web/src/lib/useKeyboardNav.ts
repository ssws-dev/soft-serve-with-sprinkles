import { useEffect, useRef, useState } from 'react'

export interface Options {
  count: number
  onActivate?: (index: number) => void
  onParent?: () => void
  onFavorite?: (index: number) => void
  onFocusSearch?: () => void
  onHelp?: () => void
  enabled?: boolean
}

/**
 * useKeyboardNav wires vim-style keyboard navigation over a flat list of
 * `count` items, returning the selected index. Keys (when not typing in an
 * input): j/k or arrows move, h/left go up a level, l/right/Enter activate,
 * gg/G jump to first/last, "/" focuses search, f favorites, ? toggles help,
 * Esc clears the selection. Modifier combos are ignored.
 */
export function useKeyboardNav({
  count,
  onActivate,
  onParent,
  onFavorite,
  onFocusSearch,
  onHelp,
  enabled = true,
}: Options) {
  const [index, setIndex] = useState(-1)
  const lastG = useRef(0)

  // Keep the selection in range as the list changes; -1 means "no selection"
  // so a fresh view starts unselected and the first j/k lands on item 0.
  useEffect(() => {
    setIndex((i) => (count === 0 || i < 0 ? -1 : Math.min(i, count - 1)))
  }, [count])

  useEffect(() => {
    if (!enabled) return
    const handler = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      const typing =
        !!target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable)

      if (typing) {
        if (e.key === 'Escape') target.blur()
        return
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return

      switch (e.key) {
        case 'j':
        case 'ArrowDown':
          e.preventDefault()
          setIndex((i) => Math.min(count - 1, i + 1))
          break
        case 'k':
        case 'ArrowUp':
          e.preventDefault()
          setIndex((i) => Math.max(0, i - 1))
          break
        case 'h':
        case 'ArrowLeft':
          if (onParent) {
            e.preventDefault()
            onParent()
          }
          break
        case 'l':
        case 'ArrowRight':
        case 'Enter':
          if (count > 0) {
            e.preventDefault()
            if (index < 0) setIndex(0)
            else onActivate?.(index)
          }
          break
        case 'G':
          e.preventDefault()
          setIndex(Math.max(0, count - 1))
          break
        case 'g': {
          const now = Date.now()
          if (now - lastG.current < 500) {
            setIndex(0)
            lastG.current = 0
          } else {
            lastG.current = now
          }
          break
        }
        case '/':
          e.preventDefault()
          onFocusSearch?.()
          break
        case 'f':
          onFavorite?.(index)
          break
        case '?':
          e.preventDefault()
          onHelp?.()
          break
        case 'Escape':
          setIndex(-1)
          break
      }
    }
    window.addEventListener('keydown', handler)
    return () => window.removeEventListener('keydown', handler)
  }, [enabled, count, index, onActivate, onParent, onFavorite, onFocusSearch, onHelp])

  return { index, setIndex }
}

/**
 * useListNav wraps useKeyboardNav for a scrollable list: it owns a container
 * ref (selected item is scrolled into view via its data-idx attribute) and a
 * help-overlay toggle bound to "?".
 */
export function useListNav(opts: Options) {
  const containerRef = useRef<HTMLDivElement>(null)
  const [help, setHelp] = useState(false)
  const nav = useKeyboardNav({ ...opts, onHelp: () => setHelp((s) => !s) })
  useEffect(() => {
    if (nav.index < 0) return
    containerRef.current
      ?.querySelector<HTMLElement>(`[data-idx="${nav.index}"]`)
      ?.scrollIntoView({ block: 'nearest' })
  }, [nav.index])
  return { ...nav, containerRef, help, setHelp }
}
