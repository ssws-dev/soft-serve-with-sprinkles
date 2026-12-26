import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { ChangeId } from '../ChangeId'

afterEach(cleanup)

describe('ChangeId', () => {
  it('shows the first eight letters and carries the whole ID', () => {
    render(<ChangeId id="nqxxttvktmwrwywozvwxotqmpyxvxkws" />)
    const el = screen.getByLabelText('jj change nqxxttvktmwrwywozvwxotqmpyxvxkws')
    expect(el.textContent).toBe('nqxxttvk')
  })

  it('shows nothing for a commit that was not made with jj', () => {
    const { container } = render(<ChangeId />)
    expect(container.innerHTML).toBe('')
  })
})
