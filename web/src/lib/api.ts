import type { ZodType } from 'zod'
import { getToken } from './token'

const BASE = '/api/v1'

/** ApiError carries the HTTP status alongside the server's error message. */
export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
    this.name = 'ApiError'
  }
}

/** apiGet fetches JSON from the API and validates it against a Zod schema. */
export async function apiGet<T>(path: string, schema: ZodType<T>): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  const token = getToken()
  if (token) headers.Authorization = `token ${token}`
  const res = await fetch(BASE + path, { headers })
  const text = await res.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      throw new ApiError(res.status, 'invalid JSON response')
    }
  }
  if (!res.ok) {
    const msg =
      data && typeof data === 'object' && 'error' in data
        ? String((data as { error: unknown }).error)
        : `request failed (${res.status})`
    throw new ApiError(res.status, msg)
  }
  return schema.parse(data)
}

/**
 * apiDownload fetches a file from the API and hands it to the browser as a
 * download. A plain link cannot do this for a private repository: the
 * access token lives in this page and only travels on requests it makes.
 */
export async function apiDownload(path: string, filename: string): Promise<void> {
  const headers: Record<string, string> = {}
  const token = getToken()
  if (token) headers.Authorization = `token ${token}`
  const res = await fetch(BASE + path, { headers })
  if (!res.ok) throw new ApiError(res.status, `download failed (${res.status})`)
  const url = URL.createObjectURL(await res.blob())
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

/**
 * repoUrl builds an API path for a repo endpoint. The repo name is left
 * unescaped so its slashes act as path separators (the API greedy-matches it),
 * while ref/path/sha travel as encoded query params.
 */
export function repoUrl(
  repo: string,
  sub = '',
  params: Record<string, string | number | undefined> = {},
): string {
  const qs = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== '') qs.set(k, String(v))
  }
  const q = qs.toString()
  return `/repos/${repo}${sub}${q ? `?${q}` : ''}`
}
