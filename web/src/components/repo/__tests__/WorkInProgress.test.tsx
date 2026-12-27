import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { Wip, WipDiff } from '../../../lib/schemas'

let answer: { isLoading: boolean; data: Wip | null | undefined }
// What the companion says about each change's diff, and which were asked for.
let diffs: Record<string, WipDiff | null>
let asked: string[]
// Runs asked for, what the companion says to each, and list refreshes.
let runs: string[]
let runAnswer: string
let refreshed: number
// What the switch for running by itself was set to, and the answer to that.
let switched: boolean[]
let switchAnswer: string
vi.mock('@tanstack/react-query', () => ({
  useQueryClient: () => ({
    invalidateQueries: async () => {
      refreshed++
    },
  }),
}))
vi.mock('../../../lib/queries', () => ({
  runWipCI: async (_repo: string, id: string) => {
    runs.push(id)
    return runAnswer
  },
  setWipAuto: async (_repo: string, on: boolean) => {
    switched.push(on)
    return switchAnswer
  },
  useWip: () => answer,
  useWipDiff: (_repo: string, id: string) => {
    asked.push(id)
    return { isLoading: false, data: diffs[id] ?? null }
  },
}))
// The diff viewer has its own tests; here it only has to get the patch.
vi.mock('../../DiffView', () => ({
  default: ({ patch }: { patch: string }) => <pre data-testid="patch">{patch}</pre>,
}))

import WorkInProgress from '../WorkInProgress'

afterEach(cleanup)
beforeEach(() => {
  diffs = {}
  asked = []
  runs = []
  runAnswer = ''
  refreshed = 0
  switched = []
  switchAnswer = ''
})

const stack = {
  commits: [
    {
      id: 'aaaaaaaa11111111',
      change_id: 'xsnzsonmkkkkkkkkllllllllmmmmmmmm',
      subject: '',
      author: 'Bob',
      when: 1798320000,
      working_copy: ['default'],
    },
    {
      id: 'bbbbbbbb22222222',
      change_id: 'kvsnszzrkkkkkkkkllllllllmmmmmmmm',
      subject: 'wip: second step',
      author: 'Bob',
      when: 1798310000,
      conflict: true,
    },
  ],
  base: 'cccccccc33333333',
  base_branches: ['main'],
}

describe('WorkInProgress', () => {
  it('lists each person with their stack, newest first, and where it starts', () => {
    answer = {
      isLoading: false,
      data: {
        users: [
          { user: 'alice', stacks: [], bookmarks: [] },
          {
            user: 'bob',
            stacks: [stack],
            bookmarks: [{ name: 'bob/feature', state: 'conflicted' }],
          },
        ],
      },
    }
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    // Someone with nothing in progress is not listed.
    expect(screen.queryByLabelText('work in progress by alice')).toBeNull()
    const bob = within(screen.getByLabelText('work in progress by bob'))
    const rows = bob.getAllByRole('listitem')
    expect(rows[0].textContent).toContain('(no description yet)')
    expect(rows[0].textContent).toContain('being edited')
    expect(rows[0].textContent).toContain('xsnzsonm')
    expect(rows[1].textContent).toContain('wip: second step')
    expect(rows[1].textContent).toContain('conflict')
    expect(bob.getByText('main')).toBeTruthy()
    expect(bob.getByText(/moved here and on the forge/)).toBeTruthy()
  })

  it('says so when everything is on a branch', () => {
    answer = { isLoading: false, data: { users: [{ user: 'alice', stacks: [], bookmarks: [] }] } }
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    expect(screen.getByText(/Nothing in progress/)).toBeTruthy()
  })

  const bobs = (): Wip => ({ users: [{ user: 'bob', stacks: [stack], bookmarks: [] }] })

  it('opens a change in place to show its files and patch, and closes it again', () => {
    answer = { isLoading: false, data: bobs() }
    diffs['bbbbbbbb22222222'] = {
      id: 'bbbbbbbb22222222',
      description: 'wip: second step\n\nwhy it is needed',
      author: 'Bob',
      when: 1798310000,
      stats: { files: 3, additions: 4, deletions: 1 },
      files: [
        { name: 'a.go', additions: 4, deletions: 1, binary: false, status: 'modified' },
        {
          name: 'new.txt',
          oldName: 'old.txt',
          additions: 0,
          deletions: 0,
          binary: false,
          status: 'renamed',
        },
        { name: 'logo.png', additions: 0, deletions: 0, binary: true, status: 'added' },
      ],
      patch: 'diff --git a/a.go b/a.go\n+added line\n',
    }
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    // Nothing is asked of the companion until a change is opened.
    expect(asked).toEqual([])
    const row = screen.getByRole('button', { name: /wip: second step/ })
    expect(row.getAttribute('aria-expanded')).toBe('false')
    fireEvent.click(row)
    expect(row.getAttribute('aria-expanded')).toBe('true')
    expect(asked).toContain('bbbbbbbb22222222')
    expect(asked).not.toContain('aaaaaaaa11111111')
    expect(screen.getByText('why it is needed')).toBeTruthy()
    expect(screen.getByText('old.txt → new.txt')).toBeTruthy()
    expect(screen.getByText('binary')).toBeTruthy()
    expect(screen.getByText(/in 3 files/)).toBeTruthy()
    expect(screen.getByTestId('patch').textContent).toContain('+added line')
    expect(screen.queryByText(/only its first part/)).toBeNull()

    fireEvent.click(row)
    expect(screen.queryByTestId('patch')).toBeNull()
  })

  it('says when a long diff was cut', () => {
    answer = { isLoading: false, data: bobs() }
    diffs['bbbbbbbb22222222'] = {
      id: 'bbbbbbbb22222222',
      description: 'wip: second step',
      author: 'Bob',
      when: 1798310000,
      stats: { files: 1, additions: 90000, deletions: 0 },
      files: [{ name: 'big.txt', additions: 90000, deletions: 0, binary: false, status: 'added' }],
      patch: 'diff --git a/big.txt b/big.txt\n+x\n',
      truncated: true,
    }
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    expect(screen.getByText(/only its first part/)).toBeTruthy()
  })

  it('explains a change the companion has no diff for', () => {
    answer = { isLoading: false, data: bobs() }
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    // The newest change is seconds old and not copied over yet.
    fireEvent.click(screen.getByRole('button', { name: /no description yet/ }))
    expect(screen.getByText(/No diff yet/)).toBeTruthy()
    // The conflicted one cannot have a diff until it is resolved.
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    expect(screen.getByText(/has a conflict/)).toBeTruthy()
  })

  it('says so for a change that touches no files', () => {
    answer = { isLoading: false, data: bobs() }
    diffs['aaaaaaaa11111111'] = {
      id: 'aaaaaaaa11111111',
      description: '',
      author: 'Bob',
      when: 1798320000,
      stats: { files: 0, additions: 0, deletions: 0 },
      files: [],
      patch: '',
    }
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: /no description yet/ }))
    expect(screen.getByText(/touches no files/)).toBeTruthy()
    expect(screen.queryByTestId('patch')).toBeNull()
  })

  const diffOfSecond = (): WipDiff => ({
    id: 'bbbbbbbb22222222',
    description: 'wip: second step',
    author: 'Bob',
    when: 1798310000,
    stats: { files: 1, additions: 1, deletions: 0 },
    files: [{ name: 'a.go', additions: 1, deletions: 0, binary: false, status: 'modified' }],
    patch: 'diff --git a/a.go b/a.go\n+x\n',
  })
  const withCI = (ci?: Wip['users'][0]['stacks'][0]['commits'][0]['ci'], on = true): Wip => ({
    ci: on,
    users: [
      {
        user: 'bob',
        stacks: [{ ...stack, commits: [stack.commits[0], { ...stack.commits[1], ci }] }],
        bookmarks: [],
      },
    ],
  })

  it('offers no CI where the server has no runner for changes in progress', () => {
    answer = { isLoading: false, data: withCI(undefined, false) }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    expect(screen.getByTestId('patch')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Run CI/ })).toBeNull()
  })

  it('runs CI on an open change and refreshes the list', async () => {
    answer = { isLoading: false, data: withCI() }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    // Nothing about CI on a closed row that has never been run.
    expect(screen.queryByLabelText(/^CI /)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Run CI' }))
    await waitFor(() => expect(refreshed).toBe(1))
    expect(runs).toEqual(['bbbbbbbb22222222'])
    expect(screen.queryByText(/did not take the run/)).toBeNull()
  })

  it('says why a run was not taken', async () => {
    answer = { isLoading: false, data: withCI() }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    runAnswer = 'The CI runner did not take the run.'
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Run CI' }))
    expect(await screen.findByText('The CI runner did not take the run.')).toBeTruthy()
  })

  it('shows how the last run went, on the row and in the open change', () => {
    answer = {
      isLoading: false,
      data: withCI({
        state: 'failure',
        description: 'act: workflows failed',
        target_url: 'https://ci.example/runs/7',
        updated_at: 1798310500,
        by: 'alice',
      }),
    }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    expect(screen.getByLabelText('CI failed')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    expect(screen.getByText(/act: workflows failed/).textContent).toContain('asked for by alice')
    expect(screen.getByRole('link', { name: /details/ }).getAttribute('href')).toBe(
      'https://ci.example/runs/7',
    )
    expect(screen.getByRole('button', { name: 'Run CI again' })).toHaveProperty('disabled', false)
  })

  it('does not offer a second run while one is under way', () => {
    answer = {
      isLoading: false,
      data: withCI({ state: 'pending', description: 'queued', updated_at: 1798310500 }),
    }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    expect(screen.getByLabelText('CI running')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    expect(screen.getByRole('button', { name: 'Run CI' })).toHaveProperty('disabled', true)
  })

  it('says when the run shown was of an earlier version of the change', () => {
    answer = {
      isLoading: false,
      data: withCI({
        state: 'success',
        updated_at: 1798310500,
        by: 'auto',
        commit: 'cccccccc33333333',
      }),
    }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    expect(screen.getByLabelText('CI passed for an earlier version')).toBeTruthy()
    expect(screen.queryByLabelText('CI passed')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    const line = screen.getByText(/CI passed for an earlier version/).textContent ?? ''
    expect(line).toContain('(ccccccc)')
    expect(line).toContain('run by itself')
    // This version has not been run: the button asks for a first run.
    expect(screen.getByRole('button', { name: 'Run CI' })).toHaveProperty('disabled', false)
    expect(screen.queryByRole('button', { name: 'Run CI again' })).toBeNull()
  })

  it('lets this version be run while an earlier one is still running', () => {
    answer = {
      isLoading: false,
      data: withCI({ state: 'pending', updated_at: 1798310500, commit: 'cccccccc33333333' }),
    }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    expect(screen.getByRole('button', { name: 'Run CI' })).toHaveProperty('disabled', false)
  })

  const withPreview = (current: boolean): Wip => {
    const data = withCI({ state: 'success', updated_at: 1798310500 })
    data.users[0].stacks[0].commits[1].preview = {
      url: 'https://ci.example/preview/team__app/r1/1798400000.abc/',
      commit: current ? 'bbbbbbbb22222222' : 'cccccccc33333333',
      current,
      updated_at: 1798310500,
      expires: 1798400000,
    }
    return data
  }

  it('links to the preview a run built and copies the link to share', async () => {
    answer = { isLoading: false, data: withPreview(true) }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    const copied: string[] = []
    Object.assign(navigator, {
      clipboard: {
        writeText: async (text: string) => {
          copied.push(text)
        },
      },
    })
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    // The closed row says there is one.
    expect(
      within(screen.getByRole('button', { name: /wip: second step/ })).getByText('preview'),
    ).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    const link = screen.getByRole('link', { name: /preview/ })
    expect(link.getAttribute('href')).toBe(
      'https://ci.example/preview/team__app/r1/1798400000.abc/',
    )
    expect(link.getAttribute('rel')).toBe('noreferrer')
    expect(screen.queryByText(/of an earlier version/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Copy link to share' }))
    expect(await screen.findByRole('button', { name: 'Link copied' })).toBeTruthy()
    expect(copied).toEqual(['https://ci.example/preview/team__app/r1/1798400000.abc/'])
  })

  it('says when the preview is of an earlier version', () => {
    answer = { isLoading: false, data: withPreview(false) }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    expect(screen.getByText('of an earlier version (ccccccc)')).toBeTruthy()
  })

  it('shows no preview for a change that has none', () => {
    answer = { isLoading: false, data: withCI({ state: 'success', updated_at: 1798310500 }) }
    diffs['bbbbbbbb22222222'] = diffOfSecond()
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: /wip: second step/ }))
    expect(screen.queryByRole('link', { name: /preview/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /Copy link/ })).toBeNull()
  })

  it('switches running by itself on and off for the repository', async () => {
    answer = { isLoading: false, data: withCI() }
    const view = render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    const box = screen.getByRole('checkbox', { name: /Run CI by itself/ })
    expect(box).toHaveProperty('checked', false)
    fireEvent.click(box)
    await waitFor(() => expect(refreshed).toBe(1))
    expect(switched).toEqual([true])
    answer = { isLoading: false, data: { ...withCI(), auto: true } }
    view.rerender(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    expect(screen.getByRole('checkbox', { name: /Run CI by itself/ })).toHaveProperty(
      'checked',
      true,
    )
    fireEvent.click(screen.getByRole('checkbox', { name: /Run CI by itself/ }))
    await waitFor(() => expect(switched).toEqual([true, false]))
  })

  it('says when the switch could not be changed, and has none without a runner', async () => {
    answer = { isLoading: false, data: withCI() }
    switchAnswer = 'That could not be changed right now.'
    const view = render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    fireEvent.click(screen.getByRole('checkbox', { name: /Run CI by itself/ }))
    expect(await screen.findByText('That could not be changed right now.')).toBeTruthy()
    answer = { isLoading: false, data: withCI(undefined, false) }
    view.rerender(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    expect(screen.queryByRole('checkbox')).toBeNull()
  })

  it('keeps the switch when nothing is in progress', () => {
    answer = { isLoading: false, data: { users: [], ci: true, auto: true } }
    render(<WorkInProgress repo="team/app" onOpenCommit={() => {}} />)
    expect(screen.getByRole('checkbox', { name: /Run CI by itself/ })).toHaveProperty(
      'checked',
      true,
    )
    expect(screen.getByText(/Nothing in progress/)).toBeTruthy()
  })
})
