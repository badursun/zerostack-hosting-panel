import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { Site, SiteForms, SiteFormsTurnstile } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { TurnstileSheet } from './TurnstileSheet'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function hold<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

const site = { id: 's_1', name: 'Site', domains: [{ name: 'site.example.com', display: 'site.example.com', primary: true }] } as Site
const makeForms = (patch: Partial<SiteForms['settings']> = {}): SiteForms => ({
  enabled: true,
  settings: {
    recipients: ['owner@example.com'],
    subject: 'New message from {site}',
    thanks_path: '/thanks',
    retention_days: 30,
    mails_per_hour: 10,
    turnstile_site_key: '',
    turnstile_secret_set: false,
    ...patch,
  },
  state: 'ready',
  counts: { waiting: 0, failed: 0, quarantine: 0, sent_30d: 0, trapped_30d: 0 },
  owner_email: 'owner@example.com',
  recipients_effective: ['owner@example.com'],
  turnstile_problem: '',
})

let status: SiteFormsTurnstile
let calls: { method: string; path: string; body?: unknown }[]
let previewAnswer: () => Response | Promise<Response>
let applyAnswer: () => Response | Promise<Response>
let testAnswer: () => Response | Promise<Response>

const baseStatus = (patch: Partial<SiteFormsTurnstile> = {}): SiteFormsTurnstile => ({
  domains: ['site.example.com'],
  enabled: false,
  site_key: '',
  secret_set: false,
  problem: '',
  cloudflare: { configured: true, ready: true, account_id: 'cf_1', account_label: 'Demo Cloudflare', missing_permissions: [] },
  ...patch,
})

const appliedStatus = (patch: Partial<SiteFormsTurnstile> = {}) =>
  baseStatus({
    enabled: true,
    site_key: '0xNEW1',
    secret_set: true,
    assignment: { account_id: 'cf_1', account_label: 'Demo Cloudflare', widget_name: 'ZeroStack 1', sitekey: '0xNEW1', managed: true },
    ...patch,
  })

const planBody = {
  confirm: 'c1',
  account_id: 'cf_1',
  account_label: 'Demo Cloudflare',
  action: 'create_widget',
  widget_name: 'ZeroStack 1',
  widget_sitekey: '',
  new_widget: true,
  old_domains: [],
  new_domains: ['site.example.com'],
  added_domains: ['site.example.com'],
  removed_domains: [],
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  status = baseStatus()
  previewAnswer = () => json(planBody)
  applyAnswer = () => json(appliedStatus())
  testAnswer = () => json({ ok: true })
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(String(input), 'http://localhost')
      const method = init?.method ?? 'GET'
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      calls.push({ method, path: url.pathname, body })
      if (url.pathname === '/api/sites/s_1/forms/turnstile' && method === 'GET') return json(status)
      if (url.pathname === '/api/sites/s_1/forms/turnstile/preview') return previewAnswer()
      if (url.pathname === '/api/sites/s_1/forms/turnstile/apply') return applyAnswer()
      if (url.pathname === '/api/sites/s_1/forms/turnstile/test') return testAnswer()
      if (url.pathname === '/api/sites/s_1/forms' && method === 'PUT') return json(makeForms({ turnstile_site_key: body?.settings?.turnstile_site_key ?? '', turnstile_secret_set: true }))
      return json({ error: { code: 'request.not_found' } }, 404)
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function show(forms = makeForms(), onEnableForms: () => void = vi.fn()) {
  const onClose = vi.fn()
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>
            <SheetStackProvider>
              <TurnstileSheet site={site} forms={forms} open onClose={onClose} onEnableForms={onEnableForms} />
            </SheetStackProvider>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  return onClose
}

const previewCalls = () => calls.filter((c) => c.path.endsWith('/preview'))
const applyCalls = () => calls.filter((c) => c.path.endsWith('/apply'))

it('previews the shared widget, asks once and applies it with the confirm token', async () => {
  const onClose = show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  expect(await sheet.findByText('Connected account: Demo Cloudflare')).toBeInTheDocument()
  fireEvent.click(sheet.getByRole('button', { name: 'Preview setup' }))
  await sheet.findByRole('button', { name: 'Use this widget' })
  const plan = sheet.getByRole('region', { name: 'What will change' })
  expect(within(plan).getByText('Demo Cloudflare')).toBeInTheDocument()
  const table = within(plan).getByRole('table', { name: 'What will change' })
  expect(within(table).getByText('ZeroStack 1')).toBeInTheDocument()
  expect(within(table).getByText('site.example.com')).toBeInTheDocument()
  expect(within(table).getByText('Now')).toBeInTheDocument()
  expect(within(table).getByText('After')).toBeInTheDocument()
  fireEvent.click(sheet.getByRole('button', { name: 'Use this widget' }))
  const confirm = await screen.findByRole('alertdialog')
  expect(within(confirm).getByText('Use Turnstile widget ZeroStack 1?')).toBeInTheDocument()
  fireEvent.click(within(confirm).getByRole('button', { name: 'Use this widget' }))
  expect(await screen.findByText('Turnstile is on.')).toBeInTheDocument()
  expect(onClose).not.toHaveBeenCalled()
  const result = screen.getByRole('status')
  expect(within(result).getByText('ZeroStack 1')).toBeInTheDocument()
  expect(within(result).getByText('site.example.com')).toBeInTheDocument()
  await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
  expect(applyCalls()).toHaveLength(1)
  expect(applyCalls()[0]?.body).toEqual({ confirm: 'c1' })
  fireEvent.click(screen.getByRole('button', { name: 'Done' }))
  expect(onClose).toHaveBeenCalled()
})

it('shows the preview busy state, holds the plan area, ignores a second click and keeps an error for retry', async () => {
  const gate = hold<Response>()
  previewAnswer = () => gate.promise
  show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  fireEvent.click(await sheet.findByRole('button', { name: 'Preview setup' }))
  const busy = await sheet.findByRole('button', { name: 'Checking Cloudflare…' })
  expect(busy).toBeDisabled()
  expect(busy).toHaveAttribute('aria-busy', 'true')
  expect(await sheet.findByRole('status')).toHaveTextContent('Checking Cloudflare…')
  expect(sheet.getByRole('region', { name: 'What will change' })).toHaveAttribute('aria-busy', 'true')
  fireEvent.click(busy)
  expect(previewCalls()).toHaveLength(1)
  await act(async () => {
    gate.resolve(json({ error: { code: 'forms.turnstile_no_space', params: { max: 20 } } }, 422))
    await gate.promise
  })
  const alert = await sheet.findByRole('alert')
  expect(alert).toHaveTextContent('All 20 Turnstile widgets of the connected Cloudflare account are in use. Free a widget or use a manual key.')
  expect(sheet.getByRole('button', { name: 'Preview setup' })).toBeEnabled()
  expect(sheet.queryByRole('table', { name: 'What will change' })).not.toBeInTheDocument()
  previewAnswer = () => json(planBody)
  fireEvent.click(sheet.getByRole('button', { name: 'Preview setup' }))
  await sheet.findByRole('button', { name: 'Use this widget' })
  expect(sheet.getByRole('table', { name: 'What will change' })).toBeInTheDocument()
  expect(sheet.queryByRole('alert')).not.toBeInTheDocument()
  expect(previewCalls()).toHaveLength(2)
})

it('keeps the existing plan in place while previewing again', async () => {
  show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  fireEvent.click(await sheet.findByRole('button', { name: 'Preview setup' }))
  await sheet.findByRole('button', { name: 'Use this widget' })
  const gate = hold<Response>()
  previewAnswer = () => gate.promise
  fireEvent.click(sheet.getByRole('button', { name: 'Preview setup' }))
  const busy = await sheet.findByRole('button', { name: 'Checking Cloudflare…' })
  expect(busy).toBeDisabled()
  expect(sheet.getByRole('table', { name: 'What will change' })).toBeInTheDocument()
  expect(sheet.getByRole('button', { name: 'Use this widget' })).toBeDisabled()
  await act(async () => {
    gate.resolve(json(planBody))
    await gate.promise
  })
  await waitFor(() => expect(sheet.getByRole('button', { name: 'Preview setup' })).toBeEnabled())
  expect(sheet.getByRole('table', { name: 'What will change' })).toBeInTheDocument()
})

it('keeps the sheet open with the result after a slow apply and ignores a second confirm click', async () => {
  const gate = hold<Response>()
  applyAnswer = () => gate.promise
  const onClose = show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  fireEvent.click(await sheet.findByRole('button', { name: 'Preview setup' }))
  await sheet.findByRole('button', { name: 'Use this widget' })
  fireEvent.click(sheet.getByRole('button', { name: 'Use this widget' }))
  const confirm = await screen.findByRole('alertdialog')
  fireEvent.click(within(confirm).getByRole('button', { name: 'Use this widget' }))
  const busy = await within(confirm).findByRole('button', { name: 'Creating widget…' })
  expect(busy).toBeDisabled()
  expect(busy).toHaveAttribute('aria-busy', 'true')
  expect(sheet.getByRole('region', { name: 'What will change', hidden: true })).toBeInTheDocument()
  fireEvent.click(busy)
  expect(applyCalls()).toHaveLength(1)
  await act(async () => {
    gate.resolve(json(appliedStatus()))
    await gate.promise
  })
  expect(await screen.findByText('Turnstile is on.')).toBeInTheDocument()
  expect(onClose).not.toHaveBeenCalled()
  expect(applyCalls()).toHaveLength(1)
  const result = screen.getByRole('status')
  expect(within(result).getByText('ZeroStack 1')).toBeInTheDocument()
  expect(within(result).getByText('site.example.com')).toBeInTheDocument()
  await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
  fireEvent.click(screen.getByRole('button', { name: 'Done' }))
  expect(onClose).toHaveBeenCalled()
})

it('keeps an apply error in the dialog and lets the user try again', async () => {
  let attempts = 0
  applyAnswer = () => {
    attempts++
    return attempts === 1 ? json({ error: { code: 'forms.turnstile_no_space', params: { max: 20 } } }, 422) : json(appliedStatus())
  }
  show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  fireEvent.click(await sheet.findByRole('button', { name: 'Preview setup' }))
  await sheet.findByRole('button', { name: 'Use this widget' })
  fireEvent.click(sheet.getByRole('button', { name: 'Use this widget' }))
  const confirm = await screen.findByRole('alertdialog')
  fireEvent.click(within(confirm).getByRole('button', { name: 'Use this widget' }))
  expect(await within(confirm).findByRole('alert')).toHaveTextContent('All 20 Turnstile widgets of the connected Cloudflare account are in use. Free a widget or use a manual key.')
  expect(confirm).toBeInTheDocument()
  const retry = within(confirm).getByRole('button', { name: 'Use this widget' })
  expect(retry).toBeEnabled()
  fireEvent.click(retry)
  expect(await screen.findByText('Turnstile is on.')).toBeInTheDocument()
  expect(attempts).toBe(2)
  await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
})

it('shows a stored secret on the field itself instead of below it', async () => {
  status = baseStatus({ enabled: true, site_key: '0xOLD', secret_set: true })
  show(makeForms({ turnstile_site_key: '0xOLD', turnstile_secret_set: true }))
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  const secret = await sheet.findByLabelText('Secret key')
  expect(secret).toHaveValue('')
  expect(secret).toHaveAttribute('type', 'password')
  expect(secret).toHaveAttribute('placeholder', '•••••••••••• (saved — enter a new value to change it)')
  expect(sheet.queryByText('A secret key is saved. Leave empty to keep it.')).not.toBeInTheDocument()
})

it('says when forms are off and leads to turning them on', async () => {
  const onEnable = vi.fn()
  const onClose = show({ ...makeForms(), enabled: false }, onEnable)
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  expect(await sheet.findByText('Forms are off for this site. Turnstile cannot check visitors until forms are on.')).toBeInTheDocument()
  fireEvent.click(sheet.getByRole('button', { name: 'Turn on forms' }))
  expect(onEnable).toHaveBeenCalled()
  expect(onClose).not.toHaveBeenCalled()
})

it('shows progress on the manual test button and ignores a second click', async () => {
  const gate = hold<Response>()
  testAnswer = () => gate.promise
  show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  fireEvent.change(await sheet.findByLabelText('Site key'), { target: { value: '0xKEY' } })
  fireEvent.change(sheet.getByLabelText('Secret key'), { target: { value: 'secret' } })
  fireEvent.click(sheet.getByRole('button', { name: 'Test key' }))
  const busy = await sheet.findByRole('button', { name: 'Testing key…' })
  expect(busy).toBeDisabled()
  expect(busy).toHaveAttribute('aria-busy', 'true')
  fireEvent.click(busy)
  expect(calls.filter((c) => c.path.endsWith('/test'))).toHaveLength(1)
  await act(async () => {
    gate.resolve(json({ ok: true }))
    await gate.promise
  })
  expect(await screen.findByText('The secret key works.')).toBeInTheDocument()
})

it('shows a key warning and saves manual keys after testing them', async () => {
  status = baseStatus({ enabled: true, site_key: '0xOLD', secret_set: true, problem: 'invalid_secret' })
  const onClose = show(makeForms({ turnstile_site_key: '0xOLD', turnstile_secret_set: true }))
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  expect(await sheet.findByText(/Cloudflare does not accept the Turnstile secret key/)).toBeInTheDocument()
  fireEvent.change(sheet.getByLabelText('Site key'), { target: { value: '0xNEW' } })
  fireEvent.change(sheet.getByLabelText('Secret key'), { target: { value: 'new-secret' } })
  fireEvent.click(sheet.getByRole('button', { name: 'Test key' }))
  expect(await screen.findByText('The secret key works.')).toBeInTheDocument()
  expect(calls.find((c) => c.path === '/api/sites/s_1/forms/turnstile/test')?.body).toEqual({ site_key: '0xNEW', secret: 'new-secret' })
  fireEvent.click(sheet.getByRole('button', { name: 'Save keys' }))
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  const put = calls.find((c) => c.path === '/api/sites/s_1/forms' && c.method === 'PUT')?.body as { settings: Record<string, unknown> }
  expect(put.settings.turnstile_site_key).toBe('0xNEW')
  expect(put.settings.turnstile_secret).toBe('new-secret')
  expect(put.settings.recipients).toEqual(['owner@example.com'])
  expect(put.settings).not.toHaveProperty('turnstile_secret_set')
})

it('tests a bad secret, keeps the sheet open and shows the error', async () => {
  testAnswer = () => json({ error: { code: 'forms.turnstile_secret_invalid' } }, 422)
  const onClose = show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  fireEvent.change(await sheet.findByLabelText('Site key'), { target: { value: '0xKEY' } })
  fireEvent.change(sheet.getByLabelText('Secret key'), { target: { value: 'bad' } })
  fireEvent.click(sheet.getByRole('button', { name: 'Test key' }))
  expect(await screen.findByText('Cloudflare did not accept the Turnstile secret key.')).toBeInTheDocument()
  expect(onClose).not.toHaveBeenCalled()
})

it('warns when an earlier attempt may have left a widget in Cloudflare', async () => {
  status = baseStatus({ orphan_warning: true })
  show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  expect(await sheet.findByText(/may have been left behind in Cloudflare/)).toBeInTheDocument()
})

it('drops the orphan warning when a preview shows the widget was never created', async () => {
  status = baseStatus({ orphan_warning: true })
  previewAnswer = () => json({ ...planBody, orphan_warning: false })
  show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  expect(await sheet.findByText(/may have been left behind in Cloudflare/)).toBeInTheDocument()
  fireEvent.click(sheet.getByRole('button', { name: 'Preview setup' }))
  await sheet.findByRole('button', { name: 'Use this widget' })
  expect(sheet.queryByText(/may have been left behind in Cloudflare/)).not.toBeInTheDocument()
})

it('keeps the cleared warning hidden when a later preview fails', async () => {
  status = baseStatus({ orphan_warning: true })
  let previews = 0
  previewAnswer = () => {
    previews++
    if (previews === 1) {
      status = baseStatus({ orphan_warning: false })
      return json({ ...planBody, orphan_warning: false })
    }
    return json({ error: { code: 'forms.turnstile_unreachable' } }, 502)
  }
  show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  expect(await sheet.findByText(/may have been left behind in Cloudflare/)).toBeInTheDocument()
  fireEvent.click(sheet.getByRole('button', { name: 'Preview setup' }))
  await sheet.findByRole('button', { name: 'Use this widget' })
  await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === '/api/sites/s_1/forms/turnstile').length).toBeGreaterThanOrEqual(2))
  fireEvent.click(sheet.getByRole('button', { name: 'Preview setup' }))
  await waitFor(() => expect(previews).toBe(2))
  expect(sheet.queryByText(/may have been left behind in Cloudflare/)).not.toBeInTheDocument()
})

it('turns Turnstile off after asking and keeps the keys', async () => {
  status = baseStatus({ enabled: true, site_key: '0xOLD', secret_set: true })
  const onClose = show(makeForms({ turnstile_site_key: '0xOLD', turnstile_secret_set: true }))
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  fireEvent.click(await sheet.findByRole('button', { name: 'Turn off Turnstile' }))
  const confirm = await screen.findByRole('alertdialog')
  expect(within(confirm).getByText('Forms go on without this check. The site keeps its place, so you can switch it on again.')).toBeInTheDocument()
  fireEvent.click(within(confirm).getByRole('button', { name: 'Turn off Turnstile' }))
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  const put = calls.find((c) => c.path === '/api/sites/s_1/forms' && c.method === 'PUT')?.body as { settings: Record<string, unknown> }
  expect(put.settings.turnstile_site_key).toBe('')
  expect(await screen.findByText('Turnstile switched off.')).toBeInTheDocument()
})
