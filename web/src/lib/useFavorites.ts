import { useCallback, useEffect, useState } from 'react'

const KEY = 'sprinkles:favorites'

function read(): string[] {
  try {
    const raw = localStorage.getItem(KEY)
    const parsed: unknown = raw ? JSON.parse(raw) : []
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string') : []
  } catch {
    return []
  }
}

/**
 * useFavorites persists a list of favorited repo names in localStorage (no
 * account needed) and keeps it in sync across tabs. Order is insertion order.
 */
export function useFavorites() {
  const [favorites, setFavorites] = useState<string[]>(read)

  useEffect(() => {
    const onStorage = (e: StorageEvent) => {
      if (e.key === KEY) setFavorites(read())
    }
    window.addEventListener('storage', onStorage)
    return () => window.removeEventListener('storage', onStorage)
  }, [])

  const toggle = useCallback((name: string) => {
    setFavorites((cur) => {
      const next = cur.includes(name) ? cur.filter((n) => n !== name) : [...cur, name]
      try {
        localStorage.setItem(KEY, JSON.stringify(next))
      } catch {
        /* ignore quota/availability errors */
      }
      return next
    })
  }, [])

  const isFavorite = useCallback((name: string) => favorites.includes(name), [favorites])

  return { favorites, isFavorite, toggle }
}
