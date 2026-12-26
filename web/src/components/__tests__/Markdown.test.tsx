import { cleanup, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it } from 'vitest'
import Markdown from '../Markdown'
import { isRelative, resolveRepoPath } from '../../lib/mdlinks'

afterEach(cleanup)

const base = { repo: 'team/app', ref: 'main', path: 'docs/guide/install.md' }

describe('resolveRepoPath', () => {
  it('resolves against the directory of the file', () => {
    expect(resolveRepoPath(base, 'config.md')).toEqual({ path: 'docs/guide/config.md', hash: '' })
    expect(resolveRepoPath(base, './img/a%20b.png')).toEqual({
      path: 'docs/guide/img/a b.png',
      hash: '',
    })
    expect(resolveRepoPath(base, '../../README.md#security')).toEqual({
      path: 'README.md',
      hash: '#security',
    })
    expect(resolveRepoPath(base, '../?x=1')).toEqual({ path: 'docs', hash: '' })
    expect(resolveRepoPath({ ...base, path: 'README.md' }, 'docs/install.md')).toEqual({
      path: 'docs/install.md',
      hash: '',
    })
  })

  it('leaves alone what is not a relative path, or climbs out of the repository', () => {
    for (const href of [
      'https://x.test/a',
      '//x.test/a',
      '/r/other',
      '#top',
      'mailto:a@b.test',
      'javascript:alert(1)',
      '',
    ])
      expect(isRelative(href)).toBe(false)
    expect(resolveRepoPath(base, '../../../etc/passwd')).toBeNull()
    expect(resolveRepoPath(base, 'https://x.test/a.png')).toBeNull()
  })
})

describe('Markdown with a base', () => {
  const md = [
    '[install](config.md#db) [up](../../README.md) [out](https://x.test/) [abs](/r/other/repo) [frag](#here)',
    '![shot](../shots/web home.png) ![remote](https://x.test/a.png)',
  ].join('\n\n')

  it('points relative links at the repository browser and images at the raw file', () => {
    render(
      <MemoryRouter>
        <Markdown base={base}>{md.replace('web home.png', 'web%20home.png')}</Markdown>
      </MemoryRouter>,
    )
    expect(screen.getByText('install').getAttribute('href')).toBe(
      '/r/team/app?ref=main&path=docs%2Fguide%2Fconfig.md#db',
    )
    expect(screen.getByText('up').getAttribute('href')).toBe('/r/team/app?ref=main&path=README.md')
    expect(screen.getByText('out').getAttribute('href')).toBe('https://x.test/')
    expect(screen.getByText('abs').getAttribute('href')).toBe('/r/other/repo')
    expect(screen.getByText('frag').getAttribute('href')).toBe('#here')
    expect(screen.getByAltText('shot').getAttribute('src')).toBe(
      '/api/v1/repos/team/app/raw?ref=main&path=docs%2Fshots%2Fweb+home.png',
    )
    expect(screen.getByAltText('remote').getAttribute('src')).toBe('https://x.test/a.png')
  })

  it('changes nothing without a base', () => {
    render(
      <MemoryRouter>
        <Markdown>{'[install](config.md) ![shot](a.png)'}</Markdown>
      </MemoryRouter>,
    )
    expect(screen.getByText('install').getAttribute('href')).toBe('config.md')
    expect(screen.getByAltText('shot').getAttribute('src')).toBe('a.png')
  })
})
