import { render, screen } from '@testing-library/react'
import { beforeEach, expect, it } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { SecretField } from './form'

beforeEach(() => localStorage.setItem('zerostack.language', 'en'))

it('shows a stored secret on the empty input itself, with a replace line instead of the hint', () => {
  render(
    <I18nProvider>
      <SecretField id="key" label="API key" stored storedHint="••••abcd" hint="Stored encrypted and never shown again." value="" onChange={() => {}} />
    </I18nProvider>,
  )
  const input = screen.getByLabelText('API key')
  expect(input).toHaveValue('')
  expect(input).toHaveAttribute('type', 'password')
  expect(input).toHaveAttribute('placeholder', '••••abcd · saved')
  expect(screen.queryByText('Stored encrypted and never shown again.')).not.toBeInTheDocument()
  expect(screen.getByText('Type a new value to replace it.')).toBeInTheDocument()
})

it('drops the replace line once a new value is typed', () => {
  render(
    <I18nProvider>
      <SecretField id="key" label="API key" stored storedHint="••••abcd" value="sk-new" onChange={() => {}} />
    </I18nProvider>,
  )
  expect(screen.queryByText('Type a new value to replace it.')).not.toBeInTheDocument()
})

it('uses a generic mask when the API has no hint and keeps the normal hint before a value is stored', () => {
  render(
    <I18nProvider>
      <SecretField id="key" label="API key" stored hint="Stored encrypted and never shown again." value="" onChange={() => {}} />
      <SecretField id="new-key" label="New API key" hint="Stored encrypted and never shown again." placeholder="sk-…" value="" onChange={() => {}} />
    </I18nProvider>,
  )
  expect(screen.getByLabelText('API key')).toHaveAttribute('placeholder', '•••••••••••• · saved')
  expect(screen.getByLabelText('New API key')).toHaveAttribute('placeholder', 'sk-…')
  expect(screen.getByText('Stored encrypted and never shown again.')).toBeInTheDocument()
})
