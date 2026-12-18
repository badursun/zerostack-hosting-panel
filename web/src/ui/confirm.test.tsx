import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { applyTheme } from '@/theme/theme'
import { ConfirmDialog } from './confirm'

beforeEach(() => localStorage.setItem('zerostack.language', 'en'))

it('a destructive action needs the exact text before it can run', async () => {
  const run = vi.fn(async () => undefined)
  const close = vi.fn()
  render(
    <I18nProvider>
      <ConfirmDialog open onOpenChange={close} title="Delete site" confirmLabel="Delete" destructive requireText="acme.example.com" description="x" onConfirm={run} />
    </I18nProvider>,
  )
  const button = await screen.findByRole('button', { name: 'Delete' })
  expect(button).toBeDisabled()
  fireEvent.change(screen.getByLabelText('Type acme.example.com to confirm'), { target: { value: 'acme.example' } })
  expect(button).toBeDisabled()
  fireEvent.change(screen.getByLabelText('Type acme.example.com to confirm'), { target: { value: ' ACME.example.com ' } })
  expect(button).toBeEnabled()
  fireEvent.click(button)
  await waitFor(() => expect(run).toHaveBeenCalledOnce())
  expect(close).toHaveBeenCalledWith(false)
})

it('applies mode, accent, contrast and status palette to <html>', () => {
  applyTheme({ mode: 'dark', color: 'ocean', contrast: 'high', status: 'cvd' })
  const html = document.documentElement
  expect(html.classList.contains('dark')).toBe(true)
  expect([html.dataset.theme, html.dataset.contrast, html.dataset.status]).toEqual(['ocean', 'high', 'cvd'])
  applyTheme({ mode: 'light', color: 'default', contrast: 'normal', status: 'standard' })
  expect(html.classList.contains('dark')).toBe(false)
})
