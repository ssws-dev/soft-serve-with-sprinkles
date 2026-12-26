import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/react'
import type { Wip } from '../../../lib/schemas'

let answer: { isLoading: boolean; data: Wip | null | undefined }
vi.mock('../../../lib/queries', () => ({ useWip: () => answer }))

import WorkInProgress from '../WorkInProgress'

afterEach(cleanup)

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
})
