import { createContext, useCallback, useContext, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { apiGet } from './api'
import { getToken, setToken } from './token'
import { userSchema } from './schemas'

interface AuthValue {
  token: string | null
  username: string | null
  admin: boolean
  isAuthenticated: boolean
  invalidToken: boolean
  signIn: (token: string) => void
  signOut: () => void
}

const AuthContext = createContext<AuthValue | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient()
  const [token, setTokenState] = useState<string | null>(getToken())

  // Keyed by token so changing it refetches the identity.
  const me = useQuery({ queryKey: ['me', token], queryFn: () => apiGet('/user', userSchema) })

  const signIn = useCallback(
    (t: string) => {
      setToken(t)
      setTokenState(t)
      qc.invalidateQueries()
    },
    [qc],
  )

  const signOut = useCallback(() => {
    setToken(null)
    setTokenState(null)
    qc.invalidateQueries()
  }, [qc])

  const value = useMemo<AuthValue>(
    () => ({
      token,
      username: me.data?.username ?? null,
      admin: me.data?.admin ?? false,
      isAuthenticated: me.data?.authenticated ?? false,
      invalidToken: me.data?.invalid ?? false,
      signIn,
      signOut,
    }),
    [token, me.data, signIn, signOut],
  )

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth(): AuthValue {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used within AuthProvider')
  return ctx
}
