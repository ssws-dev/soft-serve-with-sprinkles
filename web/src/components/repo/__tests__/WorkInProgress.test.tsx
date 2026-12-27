import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { Wip, WipDiff } from '../../../lib/schemas'

let answer: { isLoading: boolean; data: Wip | null | undefined }
// What the companion says about each change's diff, and which were asked for.
let diffs: Record<string, WipDiff | null>
let asked: string[]
vi.mock('../../../lib/queries', () => ({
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
})
