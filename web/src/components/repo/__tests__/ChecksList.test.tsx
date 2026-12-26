import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import ChecksList from '../ChecksList'

const check = (n: number, over: Record<string, unknown> = {}) => ({
  sha: String(n).repeat(40),
  shortSha: String(n).repeat(7),
  summary: `commit number ${n}`,
  context: 'sprinkle-runner',
  state: 'success',
  description: 'act: workflows passed',
  targetUrl: `https://ci.example.test/runs/x/${n}`,
  hasLog: true,
  createdAt: '2026-12-25T00:00:00Z',
  updatedAt: '2026-12-25T00:00:00Z',
  ...over,
})

function mockApi(pages: Record<number, { checks: unknown[]; hasMore: boolean }>) {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      const page = Number(new URL(url, 'http://x').searchParams.get('page') ?? '1')
      return new Response(JSON.stringify({ page, ...pages[page] }), { status: 200 })
    }),
  )
  return calls
}

function renderList(onOpenCommit = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <ChecksList repo="team/app" onOpenCommit={onOpenCommit} />
    </QueryClientProvider>,
  )
  return onOpenCommit
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('ChecksList', () => {
  it('lists checks with their commits and pages through older ones', async () => {
    const calls = mockApi({
      1: {
        checks: [check(1), check(2, { state: 'failure', hasLog: false, summary: '' })],
        hasMore: true,
      },
      2: { checks: [check(3)], hasMore: false },
    })
    const onOpenCommit = renderList()

    expect(await screen.findByText('commit number 1')).toBeTruthy()
    expect(screen.getByText('1111111')).toBeTruthy()
    // A commit that is gone still has its check listed.
    expect(screen.getByText('(commit no longer in this repository)')).toBeTruthy()
    // Only the check with a log offers one.
    expect(screen.getAllByRole('button', { name: 'show log' })).toHaveLength(1)

    fireEvent.click(screen.getByText('commit number 1'))
    expect(onOpenCommit).toHaveBeenCalledWith('1'.repeat(40))

    fireEvent.click(screen.getByRole('button', { name: 'Older →' }))
    expect(await screen.findByText('commit number 3')).toBeTruthy()
    expect(calls.some((u) => u.includes('/repos/team/app/checks') && u.includes('page=2'))).toBe(
      true,
    )
    expect((screen.getByRole('button', { name: 'Older →' }) as HTMLButtonElement).disabled).toBe(
      true,
    )
  })

  it('says so when nothing has been reported', async () => {
    mockApi({ 1: { checks: [], hasMore: false } })
    renderList()
    expect(
      await screen.findByText('No checks have been reported for this repository.'),
    ).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Older →' })).toBeNull()
  })
})
