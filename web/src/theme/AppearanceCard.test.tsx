import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, expect, it } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { AppearanceCard } from './AppearanceCard'
import { ThemeProvider } from './provider'

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  localStorage.removeItem('zerostack.theme')
})

function show() {
  return render(
    <I18nProvider>
      <ThemeProvider>
        <AppearanceCard />
      </ThemeProvider>
    </I18nProvider>,
  )
}

it('uses radio groups with roving focus and arrow-key selection', async () => {
  show()
  const modes = await screen.findByRole('radiogroup', { name: 'Colour mode' })
  const system = within(modes).getByRole('radio', { name: 'System' })
  const light = within(modes).getByRole('radio', { name: 'Light' })
  expect(system).toHaveAttribute('aria-checked', 'true')
  expect(light).toHaveAttribute('aria-checked', 'false')
  // The group is one tab stop (Radix roving focus); the focused radio keeps the tab stop.
  expect(modes).toHaveAttribute('tabindex', '0')
  expect(system).toHaveAttribute('tabindex', '-1')
  act(() => system.focus())
  expect(system).toHaveAttribute('tabindex', '0')
  fireEvent.keyDown(system, { key: 'ArrowRight' })
  await waitFor(() => expect(light).toHaveFocus())
  await waitFor(() => expect(light).toHaveAttribute('aria-checked', 'true'))
  expect(system).toHaveAttribute('aria-checked', 'false')
  expect(light).toHaveAttribute('tabindex', '0')
  expect(system).toHaveAttribute('tabindex', '-1')
  expect(JSON.parse(localStorage.getItem('zerostack.theme')!).mode).toBe('light')
  fireEvent.keyUp(light, { key: 'ArrowRight' })

  const colours = screen.getByRole('radiogroup', { name: 'Theme' })
  const ocean = within(colours).getByRole('radio', { name: 'Ocean' })
  const defaultColour = within(colours).getByRole('radio', { name: 'Default' })
  act(() => defaultColour.focus())
  fireEvent.keyDown(defaultColour, { key: 'ArrowRight' })
  await waitFor(() => expect(ocean).toHaveFocus())
  await waitFor(() => expect(ocean).toHaveAttribute('aria-checked', 'true'))
  expect(JSON.parse(localStorage.getItem('zerostack.theme')!).color).toBe('ocean')
  fireEvent.keyUp(ocean, { key: 'ArrowRight' })
  expect(screen.getByRole('radiogroup', { name: 'Contrast' })).toBeInTheDocument()
  expect(screen.getByRole('radiogroup', { name: 'Status colours' })).toBeInTheDocument()
})

it('gives appearance choices a 44px touch target only on coarse pointers', async () => {
  show()
  const light = await screen.findByRole('radio', { name: 'Light' })
  expect(light).toHaveClass('pointer-coarse:min-h-11')
  expect(screen.getByRole('radio', { name: 'Default' })).toHaveClass('pointer-coarse:min-h-11')
})
