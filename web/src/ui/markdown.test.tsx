import { render, screen } from '@testing-library/react'
import { expect, it } from 'vitest'
import { Markdown } from './markdown'

it('renders the safe Markdown subset as elements', () => {
  const source = [
    '## What changed',
    '',
    'A **bold** and *soft* line with `code`.',
    '',
    '- first item',
    '  continues here',
    '- second [notes](https://example.com/notes)',
    '',
    '1. one',
    '2. two',
    '',
    '> remember this',
    '',
    '```',
    'zerostack admin rollback',
    '```',
    '',
    '---',
  ].join('\n')
  const { container } = render(<Markdown source={source} />)
  expect(screen.getByRole('heading', { name: 'What changed' })).toBeInTheDocument()
  expect(container.querySelector('strong')).toHaveTextContent('bold')
  expect(container.querySelector('em')).toHaveTextContent('soft')
  expect(container.querySelector('code')).toHaveTextContent('code')
  expect(screen.getByText('first item continues here')).toBeInTheDocument()
  const link = screen.getByRole('link', { name: 'notes' })
  expect(link).toHaveAttribute('href', 'https://example.com/notes')
  expect(link).toHaveAttribute('rel', 'noopener noreferrer nofollow')
  expect(link).toHaveAttribute('target', '_blank')
  expect(container.querySelectorAll('ol li')).toHaveLength(2)
  expect(container.querySelector('blockquote')).toHaveTextContent('remember this')
  expect(container.querySelector('pre')).toHaveTextContent('zerostack admin rollback')
  expect(container.querySelector('hr')).toBeInTheDocument()
})

it('leaves raw HTML as text and refuses unsafe links', () => {
  const source = ['<script>alert(1)</script>', '', '<b>not bold</b> and [click](data:text/html,hi)'].join('\n')
  const { container } = render(<Markdown source={source} />)
  expect(screen.getByText('<script>alert(1)</script>')).toBeInTheDocument()
  expect(container.querySelector('script')).toBeNull()
  expect(container.querySelector('b')).toBeNull()
  expect(screen.getByText(/not bold/)).toBeInTheDocument()
  expect(container.textContent).toContain('and click')
  expect(container.querySelector('a')).toBeNull()
})

it('keeps identifiers with underscores as written', () => {
  render(<Markdown source="Set min_updatable_from before release." />)
  expect(screen.getByText('Set min_updatable_from before release.')).toBeInTheDocument()
})

it('shows a Keep a Changelog heading without its brackets and nests indented items', () => {
  const { container } = render(<Markdown source={['## [0.2.0] - 2026-12-24', '', '- **Agent** works', '  - in a draft', '    continued', '  - with preview', '- **Forms**'].join('\n')} />)
  expect(screen.getByRole('heading', { name: '0.2.0 - 2026-12-24' })).toBeInTheDocument()
  const top = container.querySelector('ul')!
  expect(top.querySelectorAll(':scope > li')).toHaveLength(2)
  const nested = top.querySelector(':scope > li > ul')!
  expect(nested.querySelectorAll(':scope > li')).toHaveLength(2)
  expect(nested.querySelector('li')!.textContent).toBe('in a draft continued')
})
