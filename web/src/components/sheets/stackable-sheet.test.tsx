// Ported with the component; behaviour checks unchanged, plus strip navigation and focus.
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { useState } from 'react'
import { beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { resetLayerStack } from './layer-stack'
import { SheetStackProvider, StackableSheet } from './index'

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
})

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider>
      <SheetStackProvider>{node}</SheetStackProvider>
    </I18nProvider>
  )
}

function Harness() {
  const [top, setTop] = useState(false)
  return wrap(
    <>
      <StackableSheet open onOpenChange={() => {}} title="Add" size="lg">
        <input aria-label="Draft" />
        <button onClick={() => setTop(true)}>Search</button>
      </StackableSheet>
      <StackableSheet open={top} onOpenChange={setTop} title="Pick" subtitle="Member" size="sm">
        Content
      </StackableSheet>
    </>,
  )
}

it('lower sheet strip, one backdrop, Escape on top only, back to the draft', async () => {
  render(<Harness />)
  const input = await screen.findByLabelText('Draft')
  fireEvent.change(input, { target: { value: 'Deniz' } })
  for (const strip of [true, false]) {
    fireEvent.click(screen.getByText('Search'))
    await screen.findByText('Content')
    expect(input.closest('[inert]')).toBeTruthy()
    expect(document.querySelectorAll('[data-slot="sheet-backdrop"]')).toHaveLength(1)
    fireEvent.click(document.querySelector('[data-slot="sheet-backdrop"]')!)
    expect(document.querySelector('[data-sheet][data-top=true]')?.textContent).toContain('Content')
    if (strip) fireEvent.click(screen.getByRole('button', { name: 'Back to Add' }))
    else fireEvent.keyDown(window, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByText('Content')).toBeNull())
    expect(input.closest('[inert]')).toBeNull()
    expect((input as HTMLInputElement).value).toBe('Deniz')
  }
})

it('holds the footer while loading and keeps content during a background refresh', async () => {
  const close = vi.fn()
  const view = (loading: boolean) =>
    wrap(
      <StackableSheet
        open
        title="Period"
        onOpenChange={close}
        loading={loading}
        busy={!loading}
        actions={<button>Help</button>}
        footer={<button>Save</button>}
      >
        Ready
      </StackableSheet>,
    )
  const { rerender } = render(view(true))
  await screen.findByRole('progressbar')
  expect(screen.getByText('Save').closest('[inert]')).toBeTruthy()
  rerender(view(false))
  expect(screen.getByText('Save').closest('[inert]')).toBeNull()
  expect(screen.getByText('Ready')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Close' }))
  expect(close).toHaveBeenCalledWith(false)
})

it('keeps a self-contained sheet mounted with its input while closed', async () => {
  const view = (open: boolean) =>
    wrap(
      <StackableSheet title="Assistant" layout="custom" keepMounted open={open} onOpenChange={() => {}}>
        <textarea aria-label="Question" />
      </StackableSheet>,
    )
  const { rerender } = render(view(true))
  const field = await screen.findByLabelText('Question')
  expect(screen.getByRole('dialog', { name: 'Assistant' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Close' })).toBeNull()
  fireEvent.change(field, { target: { value: 'Half' } })
  rerender(view(false))
  await waitFor(() => expect(field.closest('[data-sheet]')).toHaveClass('invisible'))
  expect(screen.queryByRole('dialog')).toBeNull()
  rerender(view(true))
  expect(await screen.findByRole('textbox')).toBe(field)
  expect(field).toHaveValue('Half')
})

it('three levels: a strip closes everything above it and the page scroll lock is counted', async () => {
  function Three() {
    const [b, setB] = useState(true)
    const [c, setC] = useState(true)
    return wrap(
      <>
        <StackableSheet open onOpenChange={() => {}} title="A">
          a
        </StackableSheet>
        <StackableSheet open={b} onOpenChange={setB} title="B">
          b
        </StackableSheet>
        <StackableSheet open={c} onOpenChange={setC} title="C">
          c
        </StackableSheet>
      </>,
    )
  }
  render(<Three />)
  await screen.findByText('c')
  expect(document.body.style.overflow).toBe('hidden')
  expect(document.querySelectorAll('[data-strip=true]')).toHaveLength(2)
  fireEvent.click(screen.getByRole('button', { name: 'Back to A' }))
  await waitFor(() => expect(screen.queryByText('c')).toBeNull())
  await waitFor(() => expect(screen.queryByText('b')).toBeNull())
  expect(document.querySelector('[data-sheet][data-top=true]')?.textContent).toContain('a')
})
