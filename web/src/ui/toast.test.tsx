import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider, useToast } from './toast'

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  vi.useFakeTimers()
})
afterEach(() => vi.useRealTimers())

function Buttons() {
  const toast = useToast()
  return (
    <>
      <button onClick={() => toast('saved')}>ok</button>
      <button onClick={() => toast('broken', 'error')}>bad</button>
    </>
  )
}

const pass = (ms: number) => act(() => void vi.advanceTimersByTime(ms))

it('goes after three seconds, a problem later, and not while pointed at', () => {
  render(
    <I18nProvider>
      <ToastProvider>
        <Buttons />
      </ToastProvider>
    </I18nProvider>,
  )
  fireEvent.click(screen.getByText('ok'))
  fireEvent.click(screen.getByText('bad'))
  pass(2900)
  expect(screen.getByRole('status')).toHaveTextContent('saved')
  pass(200)
  expect(screen.queryByRole('status')).toBeNull()
  // Pointing at its close button holds it; the rest of it lets clicks through.
  expect(screen.getByRole('alert').className).toContain('pointer-events-none')
  fireEvent.pointerEnter(within(screen.getByRole('alert')).getByRole('button', { name: 'Dismiss' }))
  pass(20_000)
  expect(screen.getByRole('alert')).toHaveTextContent('broken')
  fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
  expect(screen.queryByRole('alert')).toBeNull()
})
