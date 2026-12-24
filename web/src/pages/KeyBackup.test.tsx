import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { KeyBackupNotice, KeyBackupSection, SavedWithOtherKeyMark } from './KeyBackup'

let state: { key_id: string; confirmed: boolean; notice_dismissed?: boolean; other_key: string[] }
let dismissed: number
let posted: string[]

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('zerostack.language', 'en')
  posted = []
  dismissed = 0
  state = { key_id: 'a1b2c3d4e5f6', confirmed: false, other_key: [] }
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      if (init?.method === 'POST' && String(input).endsWith('/dismiss')) {
        dismissed += 1
        state = { ...state, notice_dismissed: true }
      } else if (init?.method === 'POST') {
        posted.push(String(init.body))
        state = { ...state, confirmed: true }
      }
      return new Response(JSON.stringify(state), { headers: { 'Content-Type': 'application/json' } })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function show(ui: React.ReactNode) {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>{ui}</MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows the key ID, never the key, and confirms the copy once', async () => {
  show(<KeyBackupSection />)
  expect(await screen.findByText('a1b2c3d4e5f6')).toBeInTheDocument()
  expect(screen.getByText(/Without this key a backup cannot be fully restored/)).toBeInTheDocument()
  const confirm = screen.getByRole('button', { name: 'Confirm' })
  expect(confirm).toBeDisabled()
  fireEvent.click(screen.getByLabelText('I copied the key to a safe place away from this server'))
  fireEvent.click(confirm)
  expect(await screen.findByText('The copy of this key is confirmed.')).toBeInTheDocument()
  expect(posted).toEqual(['{"key_id":"a1b2c3d4e5f6"}'])
})

it('names what was saved with another key, on the overview once and beside the connection', async () => {
  state = { ...state, confirmed: true, other_key: ['backup.s3.secret', 'cloudflare.token.cf_1', 'cloudflare.token.cf_2'] }
  show(
    <>
      <KeyBackupNotice />
      <KeyBackupSection />
      <SavedWithOtherKeyMark name="cloudflare.token.cf_2" />
      <SavedWithOtherKeyMark name="cloudflare.token.cf_9" />
    </>,
  )
  expect(await screen.findByText('3 stored passwords and keys were saved with another key and cannot be read. Enter them again.')).toBeInTheDocument()
  expect(screen.getByText('Backup storage')).toBeInTheDocument()
  expect(screen.getByText('Cloudflare account (2)')).toBeInTheDocument()
  await waitFor(() => expect(screen.getAllByText('Saved with another key')).toHaveLength(1))
  expect(screen.queryByText(/Copy the secret key to a safe place/)).not.toBeInTheDocument()
})

it('closes the reminder to copy the key for good; the settings card stays', async () => {
  show(
    <>
      <KeyBackupNotice />
      <KeyBackupSection />
    </>,
  )
  expect(await screen.findByText(/Copy the secret key to a safe place/)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: "Don't remind me again" }))
  await waitFor(() => expect(screen.queryByText(/Copy the secret key to a safe place/)).not.toBeInTheDocument())
  expect(dismissed).toBe(1)
  expect(screen.getByRole('button', { name: 'Confirm' })).toBeInTheDocument()
})

it('does not show the reminder once it was closed on the server', async () => {
  state = { ...state, notice_dismissed: true }
  show(
    <>
      <KeyBackupNotice />
      <KeyBackupSection />
    </>,
  )
  expect(await screen.findByText('a1b2c3d4e5f6')).toBeInTheDocument()
  expect(screen.queryByText(/Copy the secret key to a safe place/)).not.toBeInTheDocument()
})
