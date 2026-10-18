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

/**
 * Route each API call to its own body; the server filters repos per tenant.
 * A landing of `null` answers /landing with the 404 the server sends when
 * the file is not there.
 */
function mockApi(meta: unknown, list: unknown[], landing: unknown = null) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.endsWith('/api/v1/landing')) {
        return landing
          ? new Response(JSON.stringify(landing), { status: 200 })
          : new Response(JSON.stringify({ error: 'no landing page' }), { status: 404 })
      }
      const body = url.endsWith('/api/v1/meta')
        ? meta
        : url.endsWith('/api/v1/repos')
          ? { repos: list }
          : {}
      return new Response(JSON.stringify(body), { status: 200 })
    }),
  )
}

const tenantWithLanding = (hide_repos: boolean) => ({
  name: 'Soft Serve',
  skin: {},
  tenant: { host: 'code.example.test', prefix: 'example/', landing: { hide_repos } },
})
const landingPage = {
  repo: 'example/site',
  ref: 'main',
  path: 'README.md',
  content:
    '# Welcome to Example\n\nStart with [foo](/r/example/foo) or [upstream](https://example.com).',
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

  it('renders the landing page above the repo tree', async () => {
    mockApi(tenantWithLanding(false), repos, landingPage)
    renderHome()
    expect(await screen.findByRole('heading', { name: 'Welcome to Example' })).toBeTruthy()
    // The stock hero gives way to the landing; the tree stays.
    expect(screen.queryByText(/sprinkles/)).toBeNull()
    expect(await screen.findByRole('heading', { name: 'foo' })).toBeTruthy()
    expect(screen.getByRole('heading', { name: 'sub' })).toBeTruthy()
    // Internal links are SPA links, external ones plain anchors.
    expect(screen.getByRole('link', { name: 'foo' }).getAttribute('href')).toBe('/r/example/foo')
    expect(screen.getByRole('link', { name: 'upstream' }).getAttribute('href')).toBe(
      'https://example.com',
    )
  })

  it('hides the repo tree when the landing asks to', async () => {
    mockApi(tenantWithLanding(true), repos, landingPage)
    renderHome()
    expect(await screen.findByRole('heading', { name: 'Welcome to Example' })).toBeTruthy()
    expect(screen.queryByRole('heading', { name: 'foo' })).toBeNull()
    expect(screen.queryByRole('searchbox')).toBeNull()
    expect(screen.queryByText('Repositories')).toBeNull()
  })

  it('falls back to the plain tenant home when the landing file is missing', async () => {
    mockApi(tenantWithLanding(true), repos, null)
    renderHome()
    expect(await screen.findByRole('heading', { name: 'foo' })).toBeTruthy()
    expect(screen.queryByTestId('landing')).toBeNull()
    expect(screen.getByText(/sprinkles/)).toBeTruthy()
  })

  it('never fetches a landing without one in meta', async () => {
    mockApi({ name: 'Soft Serve', skin: {} }, repos, landingPage)
    renderHome()
    expect(await screen.findByRole('heading', { name: 'example' })).toBeTruthy()
    expect(screen.queryByTestId('landing')).toBeNull()
    const calls = (fetch as unknown as ReturnType<typeof vi.fn>).mock.calls.map((c) => String(c[0]))
    expect(calls.some((u) => u.endsWith('/api/v1/landing'))).toBe(false)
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
