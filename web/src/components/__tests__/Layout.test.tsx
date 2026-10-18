import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { ThemeProvider } from '../../lib/theme'
import { applyPalette, inlineSkin, resetInlineSkin, SKIN_VARS } from '../../lib/skin'
import Layout from '../Layout'

// The auth provider talks to /api/v1/user on mount; stub it so the test stays
// about the chrome and never touches the network.
vi.mock('../../lib/auth', () => ({
  useAuth: () => ({ isAuthenticated: false, username: '', signOut: () => {}, signIn: () => {} }),
}))

function mockMeta(body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response(JSON.stringify(body), { status: 200 })),
  )
}

/** The wordmark link (href "/"); the header also links out to upstream. */
function homeLogoSrc() {
  const home = screen.getAllByRole('link').find((l) => l.getAttribute('href') === '/')
  return home?.querySelector('img')?.getAttribute('src')
}

function renderLayout() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <ThemeProvider>
        <MemoryRouter>
          <Layout>
            <p>body</p>
          </Layout>
        </MemoryRouter>
      </ThemeProvider>
    </QueryClientProvider>,
  )
}

describe('Layout skin', () => {
  beforeEach(() => {
    window.matchMedia ??= (() =>
      ({
        matches: false,
        addEventListener() {},
        removeEventListener() {},
      }) as unknown as MediaQueryList) as never
    document.documentElement.dataset.theme = 'light'
    document.documentElement.removeAttribute('style')
    delete window.__SKIN__
    resetInlineSkin()
  })
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('renders the stock wordmark and logo without a skin', async () => {
    mockMeta({ name: 'Soft Serve', skin: {} })
    renderLayout()
    await waitFor(() => expect(document.title).toBe('Soft Serve with Sprinkles'))
    expect(screen.getByText('with Sprinkles')).toBeTruthy()
    expect(homeLogoSrc()).toBe('/sprinkles.svg')
    for (const v of SKIN_VARS) expect(document.documentElement.style.getPropertyValue(v)).toBe('')
  })

  it('renders the configured title, logo, and palette from /meta', async () => {
    mockMeta({
      name: 'Soft Serve',
      skin: {
        title: 'Middlefork Code',
        logo: '/skin/logo',
        light: { '--color-raspberry': '#123456' },
        dark: { '--color-raspberry': '#abcdef', '--color-cream': '#000000' },
      },
    })
    renderLayout()
    await waitFor(() => expect(document.title).toBe('Middlefork Code'))
    expect(screen.getByText('Middlefork Code')).toBeTruthy()
    expect(screen.queryByText('with Sprinkles')).toBeNull()
    expect(homeLogoSrc()).toBe('/skin/logo')
    const style = document.documentElement.style
    await waitFor(() => expect(style.getPropertyValue('--color-raspberry')).toBe('#123456'))
    expect(style.getPropertyValue('--color-cream')).toBe('')

    // Toggling to dark swaps the palette and clears what dark does not set.
    screen.getByRole('button', { name: /dark mode/i }).click()
    await waitFor(() => expect(style.getPropertyValue('--color-raspberry')).toBe('#abcdef'))
    expect(style.getPropertyValue('--color-cream')).toBe('#000000')
    screen.getByRole('button', { name: /light mode/i }).click()
    await waitFor(() => expect(style.getPropertyValue('--color-raspberry')).toBe('#123456'))
    expect(style.getPropertyValue('--color-cream')).toBe('')
  })

  it('keeps the instance name chip unless it repeats the skin title', async () => {
    mockMeta({ name: 'Middlefork Code', skin: { title: 'Middlefork Code' } })
    renderLayout()
    await waitFor(() => expect(document.title).toBe('Middlefork Code'))
    expect(screen.getAllByText('Middlefork Code')).toHaveLength(1)
  })

  it('never shows the bare instance name on a tenant host', async () => {
    mockMeta({
      name: 'Middle Fork',
      skin: { title: 'natorinator' },
      tenant: { host: 'natorinator.com', prefix: 'natorinator/' },
    })
    renderLayout()
    await waitFor(() => expect(document.title).toBe('natorinator'))
    expect(screen.queryByText('Middle Fork')).toBeNull()
  })

  it('prefers the server-inlined skin over /meta', async () => {
    window.__SKIN__ = { title: 'Inlined', light: { '--color-pistachio': '#0f0' } }
    mockMeta({ name: 'Soft Serve', skin: { title: 'From Meta' } })
    renderLayout()
    await waitFor(() => expect(document.title).toBe('Inlined'))
    expect(inlineSkin()?.title).toBe('Inlined')
    expect(document.documentElement.style.getPropertyValue('--color-pistachio')).toBe('#0f0')
  })

  it('ignores a malformed inline skin', () => {
    window.__SKIN__ = { light: 'not an object' }
    expect(inlineSkin()).toBeNull()
  })

  it('applyPalette only ever touches the known tokens', () => {
    applyPalette({ light: { '--color-cream': '#fff', '--evil': 'url(x)' } }, 'light')
    const style = document.documentElement.style
    expect(style.getPropertyValue('--color-cream')).toBe('#fff')
    expect(style.getPropertyValue('--evil')).toBe('')
  })
})
