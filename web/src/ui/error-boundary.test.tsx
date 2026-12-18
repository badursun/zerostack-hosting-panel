import { useState } from 'react'
import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { ErrorBoundary } from './error-boundary'

afterEach(() => vi.restoreAllMocks())

it('shows a message instead of a blank page, and the rest goes on', () => {
  localStorage.setItem('zerostack.language', 'en')
  vi.spyOn(console, 'error').mockImplementation(() => undefined) // React reports what it caught
  let broken = true
  function Part() {
    if (broken) throw new TypeError("null is not an object (evaluating 'list.length')")
    return <p>works again</p>
  }
  function Rest() {
    const [n, setN] = useState(0)
    return <button onClick={() => setN(n + 1)}>{`clicked ${n}`}</button>
  }
  render(
    <I18nProvider>
      <Rest />
      <ErrorBoundary>
        <Part />
      </ErrorBoundary>
    </I18nProvider>,
  )
  expect(screen.getByRole('alert')).toHaveTextContent('This part could not be shown.')
  fireEvent.click(screen.getByRole('button', { name: 'clicked 0' }))
  expect(screen.getByRole('button', { name: 'clicked 1' })).toBeInTheDocument()
  broken = false
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(screen.getByText('works again')).toBeInTheDocument()
})

it('tries another page afresh', () => {
  localStorage.setItem('zerostack.language', 'en')
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
  function Page({ name }: { name: string }) {
    if (name === 'broken') throw new Error('broken')
    return <p>{name}</p>
  }
  const at = (name: string) => (
    <I18nProvider>
      <ErrorBoundary resetKey={name}>
        <Page name={name} />
      </ErrorBoundary>
    </I18nProvider>
  )
  const { rerender } = render(at('broken'))
  expect(screen.getByRole('alert')).toBeInTheDocument()
  rerender(at('fine'))
  expect(screen.getByText('fine')).toBeInTheDocument()
})
