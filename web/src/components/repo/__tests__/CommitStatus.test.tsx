import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StatusList } from '../CommitStatus'

const SHA = '0123456789abcdef0123456789abcdef01234567'

const statuses = (state: string) => ({
  sha: SHA,
  overall: state,
  statuses: [
    {
      context: 'sprinkle-runner',
      state,
      description: 'act: workflows',
      targetUrl: 'https://ci.example.test/runs/x/1',
      hasLog: true,
      createdAt: '2026-12-25T00:00:00Z',
      updatedAt: '2026-12-25T00:00:00Z',
    },
    {
      context: 'elsewhere',
      state: 'success',
      description: '',
      targetUrl: 'https://other.example.test/7',
      hasLog: false,
      createdAt: '2026-12-25T00:00:00Z',
      updatedAt: '2026-12-25T00:00:00Z',
    },
  ],
})

// What the server sends for a log: an empty list and an empty line are null.
const log = (state: string) => ({
  context: 'sprinkle-runner',
  state,
  truncated: false,
  log: {
    preamble: [[{ t: 'fetching refs/heads/main' }]],
    jobs: [
      {
        workflow: 'CI',
        id: 'build',
        status: state === 'pending' ? '' : 'failure',
        info: null,
        steps: [
          { name: 'Set up job', status: 'success', lines: null },
          {
            name: 'go test',
            status: state === 'pending' ? '' : 'failure',
            duration: '6.2s',
            lines: [
              [{ t: 'ok  example/foo' }],
              null,
              [{ t: '--- FAIL: TestBar', fg: 1, b: true }],
              [{ t: '<img src=x onerror=alert(1)>' }],
            ],
          },
        ],
      },
    ],
    epilogue: null,
  },
})

function mockApi(state: string, logStatus = 200) {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      if (url.includes('/log')) {
        return logStatus === 200
          ? new Response(JSON.stringify(log(state)), { status: 200 })
          : new Response(JSON.stringify({ error: 'the runner did not return the log' }), {
              status: logStatus,
            })
      }
      return new Response(JSON.stringify(statuses(state)), { status: 200 })
    }),
  )
  return calls
}

function renderList() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <StatusList repo="team/app" sha={SHA} />
    </QueryClientProvider>,
  )
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('StatusList', () => {
  it('offers a log only for a status that has one, and fetches it on demand', async () => {
    const calls = mockApi('failure')
    renderList()

    const toggles = await screen.findAllByRole('button', { name: 'show log' })
    expect(toggles).toHaveLength(1)
    expect(screen.getAllByText('details ↗')).toHaveLength(2)
    // Nothing is fetched from the runner until someone asks.
    expect(calls.some((u) => u.includes('/log'))).toBe(false)

    fireEvent.click(toggles[0])
    await screen.findByTestId('run-log')
    const asked = calls.find((u) => u.includes('/log'))
    expect(asked).toContain(`/repos/team/app/statuses/${SHA}/log`)
    expect(asked).toContain('format=steps')
    expect(asked).toContain('context=sprinkle-runner')

    // Jobs, steps and their output, with the failed step open.
    expect(screen.getByText('CI / build')).toBeTruthy()
    expect(screen.getByText('Set up job')).toBeTruthy()
    const failed = screen.getByText('go test').closest('details')
    expect(failed?.open).toBe(true)
    expect(screen.getByText('Set up job').closest('details')?.open).toBe(false)
    expect(screen.getByText('6.2s')).toBeTruthy()

    // Colour is applied as style; log text is text, never markup.
    const fail = screen.getByText('--- FAIL: TestBar')
    expect(fail.style.fontWeight).toBe('700')
    expect(fail.style.color).not.toBe('')
    expect(screen.getByText('<img src=x onerror=alert(1)>')).toBeTruthy()
    expect(document.querySelector('img')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: 'hide log' }))
    await waitFor(() => expect(screen.queryByTestId('run-log')).toBeNull())
  })

  it('marks a run in flight and opens the step in progress', async () => {
    mockApi('pending')
    renderList()
    fireEvent.click(await screen.findByRole('button', { name: 'show log' }))
    await screen.findByTestId('run-log')
    expect(screen.getByText(/Running\. This log updates by itself\./)).toBeTruthy()
    expect(screen.getByText('go test').closest('details')?.open).toBe(true)
  })

  it('says so when the runner no longer has the log', async () => {
    mockApi('failure', 502)
    renderList()
    fireEvent.click(await screen.findByRole('button', { name: 'show log' }))
    expect(
      await screen.findByText('The runner no longer has this log, or cannot be reached.'),
    ).toBeTruthy()
  })
})
