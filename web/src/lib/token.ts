const KEY = 'sprinkles:token'

/** getToken reads the stored Soft Serve access token, if any. */
export function getToken(): string | null {
  try {
    return localStorage.getItem(KEY)
  } catch {
    return null
  }
}

/** setToken stores (or, with null, clears) the access token. */
export function setToken(token: string | null): void {
  try {
    if (token) localStorage.setItem(KEY, token)
    else localStorage.removeItem(KEY)
  } catch {
    /* ignore quota/availability errors */
  }
}
