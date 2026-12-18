import { useState } from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, expect, it } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { Select } from './select'

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.setPointerCapture ??= () => undefined
  Element.prototype.releasePointerCapture ??= () => undefined
  Element.prototype.scrollIntoView ??= () => undefined
})

function openSelect(trigger: HTMLElement) {
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false })
  fireEvent.keyDown(trigger, { key: 'Enter' })
}

it('shows options and groups, selects an option, and keeps the empty option selectable', async () => {
  const changes: string[] = []
  function Wrapper() {
    const [value, setValue] = useState('')
    return (
      <Select
        aria-label="Action"
        value={value}
        onChange={(next) => {
          changes.push(next)
          setValue(next)
        }}
        options={[
          { value: '', label: 'All actions' },
          { value: 'site.create', label: 'Create site' },
        ]}
        groups={[{ label: 'Files', options: [{ value: 'file.write', label: 'Save file' }] }]}
      />
    )
  }
  render(
    <I18nProvider>
      <Wrapper />
    </I18nProvider>,
  )
  const trigger = screen.getByRole('combobox', { name: 'Action' })
  expect(trigger).toHaveTextContent('All actions')
  openSelect(trigger)
  expect(await screen.findByRole('option', { name: 'Create site' })).toBeInTheDocument()
  expect(screen.getByText('Files')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('option', { name: 'Create site' }))
  await waitFor(() => expect(trigger).toHaveTextContent('Create site'))
  expect(changes.at(-1)).toBe('site.create')

  openSelect(trigger)
  fireEvent.click(await screen.findByRole('option', { name: 'All actions' }))
  await waitFor(() => expect(trigger).toHaveTextContent('All actions'))
  expect(changes.at(-1)).toBe('')
})

it('shows the placeholder when empty and there is no empty option', () => {
  render(
    <I18nProvider>
      <Select aria-label="Pick" value="" onChange={() => undefined} placeholder="Choose one" options={[{ value: 'a', label: 'Alpha' }]} />
    </I18nProvider>,
  )
  expect(screen.getByRole('combobox', { name: 'Pick' })).toHaveTextContent('Choose one')
})
