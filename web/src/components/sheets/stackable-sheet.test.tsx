// Ported with the component; behaviour checks unchanged, plus strip navigation and focus.
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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

function clickAndFocus(element: HTMLElement) {
  element.focus()
  fireEvent.click(element)
}

function NestedSheets() {
  const [a, setA] = useState(false)
  const [b, setB] = useState(false)
  const [c, setC] = useState(false)
  return wrap(
    <>
      <button onClick={() => setA(true)}>Open A</button>
      <main>
        <p>Page</p>
      </main>
      <StackableSheet open={a} onOpenChange={setA} title="A">
        <button onClick={() => setB(true)}>Open B</button>
      </StackableSheet>
      <StackableSheet open={b} onOpenChange={setB} title="B">
        <button onClick={() => setC(true)}>Open C</button>
      </StackableSheet>
      <StackableSheet open={c} onOpenChange={setC} title="C">
        <p>Third</p>
      </StackableSheet>
    </>,
  )
}

it('gives focus back to what opened the sheet after Escape and the close button', async () => {
  render(<NestedSheets />)
  const openA = screen.getByRole('button', { name: 'Open A' })
  clickAndFocus(openA)
  await screen.findByRole('dialog', { name: 'A' })
  // Opening moves focus into the sheet.
  await waitFor(() => expect(document.querySelector('[data-sheet][data-top="true"]')).toHaveFocus())
  fireEvent.keyDown(window, { key: 'Escape' })
  await waitFor(() => expect(openA).toHaveFocus())
  clickAndFocus(openA)
  await screen.findByRole('dialog', { name: 'A' })
  fireEvent.click(within(screen.getByRole('dialog', { name: 'A' })).getByRole('button', { name: 'Close' }))
  await waitFor(() => expect(openA).toHaveFocus())
})

it('three levels: Escape and the close button return focus to the opener on the sheet below', async () => {
  render(<NestedSheets />)
  clickAndFocus(screen.getByRole('button', { name: 'Open A' }))
  const openB = await screen.findByRole('button', { name: 'Open B' })
  clickAndFocus(openB)
  const openC = await screen.findByRole('button', { name: 'Open C' })
  clickAndFocus(openC)
  await screen.findByText('Third')
  expect(document.querySelectorAll('[data-sheet]')).toHaveLength(3)

  // Escape on the third returns to the button that opened it, inside the second.
  fireEvent.keyDown(window, { key: 'Escape' })
  await waitFor(() => expect(openC).toHaveFocus())
  // Reopen and close with the X: same return.
  clickAndFocus(openC)
  await screen.findByText('Third')
  fireEvent.click(within(screen.getByRole('dialog', { name: 'C' })).getByRole('button', { name: 'Close' }))
  await waitFor(() => expect(openC).toHaveFocus())
  // Closing the second returns to its opener inside the first.
  fireEvent.keyDown(window, { key: 'Escape' })
  await waitFor(() => expect(openB).toHaveFocus())
  // Closing the first returns to the page opener.
  fireEvent.keyDown(window, { key: 'Escape' })
  await waitFor(() => expect(screen.getByRole('button', { name: 'Open A' })).toHaveFocus())
})

it('a strip that closes everything above it lands focus on the opener inside the remaining sheet', async () => {
  render(<NestedSheets />)
  clickAndFocus(screen.getByRole('button', { name: 'Open A' }))
  const openB = await screen.findByRole('button', { name: 'Open B' })
  clickAndFocus(openB)
  const openC = await screen.findByRole('button', { name: 'Open C' })
  clickAndFocus(openC)
  await screen.findByText('Third')
  expect(document.querySelectorAll('[data-strip=true]')).toHaveLength(2)
  const strip = screen.getByRole('button', { name: 'Back to A' })
  expect(strip).toHaveClass('pointer-coarse:w-11')
  fireEvent.click(strip)
  await waitFor(() => expect(screen.queryByText('Third')).toBeNull())
  await waitFor(() => expect(screen.queryByText('Open C')).toBeNull())
  await waitFor(() => expect(openB).toHaveFocus())
})

it('falls back to the main landmark when the opener was removed before closing', async () => {
  function RemovedRow() {
    const [open, setOpen] = useState(false)
    const [row, setRow] = useState(true)
    return wrap(
      <>
        <main>
          {row && <button onClick={() => setOpen(true)}>Edit row</button>}
        </main>
        <StackableSheet open={open} onOpenChange={setOpen} title="Edit">
          <button onClick={() => setRow(false)}>Delete row</button>
        </StackableSheet>
      </>,
    )
  }
  render(<RemovedRow />)
  clickAndFocus(screen.getByRole('button', { name: 'Edit row' }))
  await screen.findByRole('dialog', { name: 'Edit' })
  fireEvent.click(screen.getByRole('button', { name: 'Delete row' }))
  expect(screen.queryByRole('button', { name: 'Edit row' })).toBeNull()
  fireEvent.keyDown(window, { key: 'Escape' })
  await waitFor(() => expect(screen.getByRole('main')).toHaveFocus())
})

it('falls back to the sheet below when the nested opener was removed', async () => {
  function RemovedNestedRow() {
    const [a, setA] = useState(true)
    const [b, setB] = useState(false)
    const [row, setRow] = useState(true)
    return wrap(
      <>
        <StackableSheet open={a} onOpenChange={setA} title="A">
          {row && <button onClick={() => setB(true)}>Open B</button>}
        </StackableSheet>
        <StackableSheet open={b} onOpenChange={setB} title="B">
          <button onClick={() => setRow(false)}>Delete row</button>
        </StackableSheet>
      </>,
    )
  }
  render(<RemovedNestedRow />)
  const openB = await screen.findByRole('button', { name: 'Open B' })
  clickAndFocus(openB)
  await screen.findByRole('dialog', { name: 'B' })
  fireEvent.click(screen.getByRole('button', { name: 'Delete row' }))
  expect(screen.queryByRole('button', { name: 'Open B' })).toBeNull()
  fireEvent.keyDown(window, { key: 'Escape' })
  await waitFor(() => expect(document.querySelector('[data-sheet][data-top="true"]')).toHaveFocus())
})

it('closing a sheet that unmounts a never-opened nested sheet still returns focus to its opener', async () => {
  function ClosingWithNested() {
    const [open, setOpen] = useState(false)
    return wrap(
      <>
        <button onClick={() => setOpen(true)}>Open</button>
        <StackableSheet open={open} onOpenChange={setOpen} title="A">
          <p>A body</p>
        </StackableSheet>
        {open && (
          <StackableSheet open={false} onOpenChange={() => {}} title="B">
            <p>B body</p>
          </StackableSheet>
        )}
      </>,
    )
  }
  render(<ClosingWithNested />)
  const openButton = screen.getByRole('button', { name: 'Open' })
  clickAndFocus(openButton)
  await screen.findByRole('dialog', { name: 'A' })
  await waitFor(() => expect(document.querySelector('[data-sheet][data-top="true"]')).toHaveFocus())
  fireEvent.keyDown(window, { key: 'Escape' })
  await waitFor(() => expect(openButton).toHaveFocus())
})
