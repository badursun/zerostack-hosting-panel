import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { tokenLink } from '@/lib/cloudflare-token'
import { TOKEN_GUIDE_STORAGE_KEY } from './CloudflareToken'
import { Cloudflare } from './Cloudflare'

let accounts: {
  id: string
  label: string
  token_hint: string
  created_at: number
  token_expires_on?: number
}[]
let calls: { key: string; body?: string }[]
let check: { zone: string; zones: number; permissions: { name: string; status: string }[] }
let holdPermission: Record<string, Promise<void>>
let postError: { status: number; code: string; params?: Record<string, string | number> } | null = null

const checkOf = (changed: Record<string, string>) => ({
  zone: 'example.com',
  zones: 1,
  permissions: ['zone_read', 'ssl_read', 'dns_write', 'cache_purge', 'ssl_edit', 'config_edit', 'bot_edit', 'turnstile_edit'].map((name) => ({ name, status: changed[name] ?? (name === 'bot_edit' ? 'readable' : 'ok') })),
})

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  localStorage.removeItem(TOKEN_GUIDE_STORAGE_KEY)
  resetLayerStack()
  calls = []
  postError = null
  check = checkOf({})
  holdPermission = {}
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
      const tried = /\/check(?:\/(\w+))?$/.exec(url.pathname)
      if (method === 'POST' && tried) {
        const result = (name: string) => check.permissions.find((p) => p.name === name)
        if (tried[1]) await holdPermission[tried[1]]
        response = tried[1] ? result(tried[1]) : { zone_id: check.zone && 'z1', zone: check.zone, account_id: 'acc-1', zones: check.zones, zone_read: result('zone_read') }
        status = 200
      } else if (method === 'GET' && url.pathname === '/api/cloudflare/accounts') {
        response = { accounts }
        status = 200
      } else if (method === 'POST' && url.pathname === '/api/cloudflare/accounts') {
        if (postError) {
          response = { error: { code: postError.code, params: postError.params } }
          status = postError.status
          postError = null
        } else {
          response = { id: 'cf_3', label: 'New', token_hint: '••••0000', created_at: 1_766_000_000_000 }
          status = 201
        }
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
  return render(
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
  accounts = [
    ...accounts,
    ...Array.from({ length: 4 }, (_, i) => ({
      id: `cf_more_${i}`,
      label: `Edge ${i}`,
      token_hint: `••••100${i}`,
      created_at: 1_766_000_000_000,
    })),
  ]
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

it('shows the filter only when there are more than five accounts', async () => {
  accounts = Array.from({ length: 5 }, (_, i) => ({
    id: `cf_${i}`,
    label: `Account ${i}`,
    token_hint: `••••200${i}`,
    created_at: 1_766_000_000_000,
  }))
  renderCloudflare()
  expect(await screen.findByText('Account 0')).toBeInTheDocument()
  expect(screen.queryByLabelText('Filter accounts')).toBeNull()
})

it('marks expired and soon-expiring tokens and warns only under 14 days', async () => {
  const now = Date.now()
  accounts = [
    { id: 'cf_expired', label: 'Expired', token_hint: '••••0001', created_at: 1_766_000_000_000, token_expires_on: now - 86_400_000 },
    { id: 'cf_soon', label: 'Soon', token_hint: '••••0002', created_at: 1_766_000_000_000, token_expires_on: now + 10 * 86_400_000 },
    { id: 'cf_fresh', label: 'Fresh', token_hint: '••••0003', created_at: 1_766_000_000_000, token_expires_on: now + 30 * 86_400_000 },
    { id: 'cf_4', label: 'Other', token_hint: '••••0004', created_at: 1_766_000_000_000 },
    { id: 'cf_5', label: 'Last', token_hint: '••••0005', created_at: 1_766_000_000_000 },
  ]
  renderCloudflare()
  expect(await screen.findByText('Expired')).toBeInTheDocument()
  expect(screen.getByText('Token expired')).toBeInTheDocument()
  expect(screen.getByText('Token expires in 10 days')).toBeInTheDocument()
  expect(screen.queryByText(/Token expires in 30 days/)).toBeNull()
  expect(screen.queryByLabelText('Filter accounts')).toBeNull()
})

it('shows parameterised Cloudflare errors with their values', async () => {
  accounts = []
  renderCloudflare()
  expect(await screen.findByText('No Cloudflare account is connected yet.')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Add account' }))
  const sheet = await screen.findByRole('dialog', { name: 'Add Cloudflare account' })
  const s = within(sheet)
  fireEvent.change(s.getByLabelText('API token'), { target: { value: 'tok-1' } })
  postError = { status: 429, code: 'cloudflare.rate_limited', params: { retry_after: 42 } }
  fireEvent.click(s.getByRole('button', { name: 'Verify and connect' }))
  expect(await s.findByText('Cloudflare asked to wait; try again in 42 seconds.')).toBeInTheDocument()
  fireEvent.change(s.getByLabelText('API token'), { target: { value: 'tok-2' } })
  postError = { status: 422, code: 'cloudflare.missing_permission', params: { permission: 'cache_purge' } }
  fireEvent.click(s.getByRole('button', { name: 'Verify and connect' }))
  expect(await s.findByText('The Cloudflare token is missing a permission: Cache Purge: Purge.')).toBeInTheDocument()
})

it('guides to the token, connects when it is pasted and then checks its permissions', async () => {
  const keys = JSON.parse(new URL(tokenLink()).searchParams.get('permissionGroupKeys') ?? '') as { key: string; type: string }[]
  expect(keys.map((k) => `${k.key}:${k.type}`)).toEqual(['zone:read', 'zone_settings:read', 'dns:edit', 'cache:purge', 'ssl_and_certificates:edit'])

  check = checkOf({ dns_write: 'missing', config_edit: 'missing' })
  renderCloudflare()
  fireEvent.click(await screen.findByRole('button', { name: 'Add account' }))
  const s = within(await screen.findByRole('dialog', { name: 'Add Cloudflare account' }))
  expect(s.getByRole('link', { name: 'Open the token form' })).toHaveAttribute('href', tokenLink())
  const guide = s.getByRole('list', { name: 'How to create the token' })
  expect(guide).toHaveTextContent('Config Rules → Edit')
  expect(guide).toHaveTextContent('Bot Management → Edit')
  expect(guide).toHaveTextContent('Turnstile → Edit')
  expect(
    s.getByText('In Policies, choose “Add more” → “Account” → “Turnstile” → “Edit”. Turnstile is account-level, so it is not in the Zone policy:'),
  ).toBeInTheDocument()
  expect(
    s.getByText(
      'The token link opens with “All accounts” and “All zones” selected. Set Zone Resources → “Include” and only the zones the panel manages. If you added the Account policy, set Account Resources → “Include” and only this account. On a shared account, never leave “All zones” — or “All accounts” if the Account policy is present.',
    ),
  ).toBeInTheDocument()

  fireEvent.paste(s.getByLabelText('API token'), { clipboardData: { getData: () => ' tok-pasted\n' } })
  expect(await s.findByText('2 permissions are missing')).toBeInTheDocument()
  expect(JSON.parse(calls.find((c) => c.key === 'POST /api/cloudflare/accounts')?.body ?? '{}')).toEqual({ token: 'tok-pasted', label: '' })
  expect(calls.some((c) => c.key === 'POST /api/cloudflare/accounts/cf_3/check')).toBe(true)
  const lines = within(s.getByRole('list', { name: 'Permission check' })).getAllByRole('listitem')
  expect(lines.filter((l) => l.textContent?.includes('Missing')).map((l) => l.textContent)).toEqual([
    expect.stringContaining('DNS → Edit'),
    expect.stringContaining('Config Rules → Edit'),
  ])

  check = checkOf({})
  fireEvent.click(s.getByRole('button', { name: 'Check again' }))
  expect(await s.findByText('The token has what it needs.')).toBeInTheDocument()
  expect(s.getByText('Reading works, editing untested')).toBeInTheDocument()
})

it('remembers the optional token checklist boxes through a reload and clears them after connecting', async () => {
  const view = renderCloudflare()
  fireEvent.click(await screen.findByRole('button', { name: 'Add account' }))
  let s = within(await screen.findByRole('dialog', { name: 'Add Cloudflare account' }))
  const boxes = s.getAllByRole('checkbox')
  expect(boxes).toHaveLength(5)
  expect(boxes.every((box) => !(box as HTMLInputElement).checked)).toBe(true)
  // The checklist is only a helper: the token field works before every box is ticked.
  expect(s.getByLabelText('API token')).toBeEnabled()
  expect(s.getByRole('button', { name: 'Verify and connect' })).toBeEnabled()
  const open = s.getByRole('checkbox', { name: 'I did this: Open Cloudflare’s token form' })
  fireEvent.click(open)
  expect(open).toBeChecked()
  expect(s.getByRole('checkbox', { name: 'I did this: Add an Account policy for Turnstile' })).not.toBeChecked()

  // A page reload (or another visit to the sheet) keeps the boxes in this browser.
  view.unmount()
  renderCloudflare()
  fireEvent.click(await screen.findByRole('button', { name: 'Add account' }))
  s = within(await screen.findByRole('dialog', { name: 'Add Cloudflare account' }))
  expect(s.getByRole('checkbox', { name: 'I did this: Open Cloudflare’s token form' })).toBeChecked()
  expect(s.getByRole('checkbox', { name: 'I did this: Add an Account policy for Turnstile' })).not.toBeChecked()

  fireEvent.paste(s.getByLabelText('API token'), { clipboardData: { getData: () => 'tok-valid' } })
  await waitFor(() => expect(calls.some((c) => c.key === 'POST /api/cloudflare/accounts')).toBe(true))
  expect(localStorage.getItem(TOKEN_GUIDE_STORAGE_KEY)).toBeNull()
})

it('checks a connected account: optional, unclear and without domains', async () => {
  check = checkOf({ config_edit: 'missing' })
  renderCloudflare()
  fireEvent.click(await screen.findByRole('button', { name: 'Check Production' }))
  const s = within(await screen.findByRole('dialog', { name: 'Permission check' }))
  expect(await s.findByText('Connected. 1 optional permission is missing')).toBeInTheDocument()
  check = checkOf({ cache_purge: 'unknown' })
  fireEvent.click(s.getByRole('button', { name: 'Check again' }))
  expect(await s.findByText('Connected, but not every permission could be checked')).toBeInTheDocument()
  check = { ...checkOf({ ssl_read: 'unknown' }), zone: '', zones: 0 }
  fireEvent.click(s.getByRole('button', { name: 'Check again' }))
  expect(await s.findByText('The token sees no domain')).toBeInTheDocument()
})

it('shows each permission as its answer comes', async () => {
  let answer = () => {}
  holdPermission = { cache_purge: new Promise((resolve) => (answer = resolve)) }
  renderCloudflare()
  fireEvent.click(await screen.findByRole('button', { name: 'Check Production' }))
  const s = within(await screen.findByRole('dialog', { name: 'Permission check' }))
  expect(await s.findByText('7 of 8')).toBeInTheDocument()
  expect(s.getByRole('progressbar', { name: 'Checking the permissions…' })).toHaveAttribute('value', '7')
  expect(s.queryByRole('button', { name: 'Check again' })).toBeNull()
  answer()
  expect(await s.findByText('The token has what it needs.')).toBeInTheDocument()
  expect(s.queryByRole('progressbar')).toBeNull()
  // All is well: coming back to the window does not check again.
  const before = calls.length
  document.dispatchEvent(new Event('visibilitychange'))
  fireEvent.click(s.getByRole('button', { name: 'Check again' }))
  await waitFor(() => expect(calls.length).toBe(before + 8))
  expect(await s.findByText('The token has what it needs.')).toBeInTheDocument()
})
