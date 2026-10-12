import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { ThemeProvider } from '../../lib/theme'
import { resetInlineSkin } from '../../lib/skin'
import Home from '../Home'

vi.mock('../../lib/auth', () => ({
  useAuth: () => ({ isAuthenticated: false, username: '', signOut: () => {}, signIn: () => {} }),
}))

const repos = [
  {
    name: 'example/foo',
    projectName: '',
    description: 'tenant repo',
    private: false,
    mirror: false,
    updatedAt: '2026-10-11T00:00:00Z',
  },
  {
    name: 'example/sub/deep',
    projectName: '',
    description: '',
    private: false,
    mirror: false,
    updatedAt: '2026-10-11T00:00:00Z',
  },
]

/** Route each API call to its own body; the server filters repos per tenant. */
function mockApi(meta: unknown, list: unknown[]) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const body = url.endsWith('/api/v1/meta')
        ? meta
        : url.endsWith('/api/v1/repos')
          ? { repos: list }
          : {}
      return new Response(JSON.stringify(body), { status: 200 })
    }),
  )
}

function renderHome(initial = '/') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <ThemeProvider>
        <MemoryRouter initialEntries={[initial]}>
          <Home />
        </MemoryRouter>
      </ThemeProvider>
    </QueryClientProvider>,
  )
}

describe('Home on a tenant host', () => {
  beforeEach(() => {
    window.matchMedia ??= (() =>
      ({
        matches: false,
        addEventListener() {},
        removeEventListener() {},
      }) as unknown as MediaQueryList) as never
    localStorage.clear()
    delete window.__SKIN__
    resetInlineSkin()
  })
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('roots the folder view at the tenant prefix', async () => {
    mockApi(
      { name: 'Soft Serve', skin: {}, tenant: { host: 'code.example.test', prefix: 'example/' } },
      repos,
    )
    renderHome()
    // The repo directly under the prefix is a card, the nested one a folder.
    expect(await screen.findByRole('heading', { name: 'foo' })).toBeTruthy()
    expect(screen.getByRole('heading', { name: 'sub' })).toBeTruthy()
    // No "example" folder to click through, and no "example" breadcrumb.
    expect(screen.queryByRole('heading', { name: 'example' })).toBeNull()
    expect(screen.queryByText('example')).toBeNull()
    // Names and links keep the prefix (white-label lite).
    expect(screen.getByText('example/foo')).toBeTruthy()
    expect(screen.getByRole('link', { name: /tenant repo/ }).getAttribute('href')).toBe(
      '/r/example/foo',
    )
  })

  it('shows breadcrumbs relative to the prefix', async () => {
    mockApi(
      { name: 'Soft Serve', skin: {}, tenant: { host: 'code.example.test', prefix: 'example/' } },
      repos,
    )
    renderHome('/?path=example%2Fsub')
    expect(await screen.findByRole('heading', { name: 'deep' })).toBeTruthy()
    expect(screen.getByText('sub')).toBeTruthy()
    expect(screen.queryByText('example')).toBeNull()
  })

  it('keeps the full tree on the bare instance', async () => {
    mockApi({ name: 'Soft Serve', skin: {} }, [
      ...repos,
      {
        name: 'other/bar',
        projectName: '',
        description: '',
        private: false,
        mirror: false,
        updatedAt: '2026-10-11T00:00:00Z',
      },
    ])
    renderHome()
    expect(await screen.findByRole('heading', { name: 'example' })).toBeTruthy()
    expect(screen.getByRole('heading', { name: 'other' })).toBeTruthy()
    expect(screen.queryByRole('heading', { name: 'foo' })).toBeNull()
  })
})
