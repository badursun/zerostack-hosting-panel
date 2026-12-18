import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { Cloudflare } from './Cloudflare'

let accounts: {
  id: string
  label: string
  token_hint: string
  created_at: number
  token_expires_on?: number
}[]
let calls: { key: string; body?: string }[]

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  accounts = [
    { id: 'cf_1', label: 'Production', token_hint: '••••1234', token_expires_on: 1_900_000_000_000, created_at: 1_766_000_000_000 },
    { id: 'cf_2', label: 'Staging', token_hint: '••••9876', created_at: 1_766_000_000_000 },
  ]
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      const body = init?.body ? String(init.body) : undefined
      calls.push({ key: `${method} ${url.pathname}`, body })
      let response: unknown = { error: { code: 'request.not_found' } }
      let status = 404
      if (method === 'GET' && url.pathname === '/api/cloudflare/accounts') {
        response = { accounts }
        status = 200
      } else if (method === 'POST' && url.pathname === '/api/cloudflare/accounts') {
        response = { id: 'cf_3', label: 'New', token_hint: '••••0000', created_at: 1_766_000_000_000 }
        status = 201
      } else if (method === 'DELETE' && url.pathname.startsWith('/api/cloudflare/accounts/')) {
        const id = url.pathname.split('/').pop()
        accounts = accounts.filter((a) => a.id !== id)
        response = { removed: true }
        status = 200
      }
      return new Response(JSON.stringify(response), { status, headers: { 'Content-Type': 'application/json' } })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderCloudflare() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <SheetStackProvider>
            <Cloudflare />
          </SheetStackProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('lists accounts, filters them and removes one with typed confirmation', async () => {
  renderCloudflare()
  expect(await screen.findByText('Production')).toBeInTheDocument()
  expect(screen.getByText('••••1234')).toBeInTheDocument()
  expect(screen.getByText(/Token expires/)).toBeInTheDocument()

  fireEvent.change(screen.getByLabelText('Filter accounts'), { target: { value: 'stag' } })
  expect(screen.queryByText('Production')).toBeNull()
  expect(screen.getByText('Staging')).toBeInTheDocument()
  fireEvent.change(screen.getByLabelText('Filter accounts'), { target: { value: '' } })

  fireEvent.click(screen.getByRole('button', { name: 'Remove Production' }))
  const dialog = await screen.findByRole('alertdialog')
  const d = within(dialog)
  const confirm = d.getByRole('button', { name: 'Remove account' })
  expect(confirm).toBeDisabled()
  fireEvent.change(d.getByLabelText('Type Production to confirm'), { target: { value: 'Production' } })
  fireEvent.click(confirm)
  await waitFor(() => expect(calls.some((c) => c.key === 'DELETE /api/cloudflare/accounts/cf_1')).toBe(true))
  await waitFor(() => expect(screen.queryByText('Production')).toBeNull())
})

it('checks the add form fields in place before sending', async () => {
  accounts = []
  renderCloudflare()
  expect(await screen.findByText('No Cloudflare account is connected yet.')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Add account' }))
  const sheet = await screen.findByRole('dialog', { name: 'Add Cloudflare account' })
  const s = within(sheet)
  const submit = s.getByRole('button', { name: 'Verify and connect' })

  fireEvent.click(submit)
  expect(await s.findByText('Enter an API token.')).toBeInTheDocument()
  expect(calls.some((c) => c.key === 'POST /api/cloudflare/accounts')).toBe(false)

  fireEvent.change(s.getByLabelText('API token'), { target: { value: 'bad token' } })
  expect(s.getByText('The token must not contain spaces or line breaks.')).toBeInTheDocument()
  fireEvent.change(s.getByLabelText('API token'), { target: { value: 'tok-valid' } })
  fireEvent.change(s.getByLabelText('Label (optional)'), { target: { value: 'x'.repeat(101) } })
  fireEvent.click(submit)
  expect(s.getByText('The label can be at most 100 characters.')).toBeInTheDocument()
  expect(calls.some((c) => c.key === 'POST /api/cloudflare/accounts')).toBe(false)

  fireEvent.change(s.getByLabelText('Label (optional)'), { target: { value: ' New ' } })
  fireEvent.click(submit)
  await waitFor(() => {
    const post = calls.find((c) => c.key === 'POST /api/cloudflare/accounts')
    expect(post).toBeTruthy()
    expect(JSON.parse(post!.body!)).toEqual({ token: 'tok-valid', label: 'New' })
  })
})
