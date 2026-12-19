import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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
let applyAnswer: () => Response
let testAnswer: () => Response

const baseStatus = (patch: Partial<SiteFormsTurnstile> = {}): SiteFormsTurnstile => ({
  domains: ['site.example.com'],
  enabled: false,
  site_key: '',
  secret_set: false,
  problem: '',
  cloudflare: { configured: true, ready: true, account_id: 'cf_1', account_label: 'Demo Cloudflare', missing_permissions: [] },
  ...patch,
})

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  status = baseStatus()
  applyAnswer = () => json(baseStatus({ enabled: true, site_key: '0xNEW1', secret_set: true }))
  testAnswer = () => json({ ok: true })
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(String(input), 'http://localhost')
      const method = init?.method ?? 'GET'
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      calls.push({ method, path: url.pathname, body })
      if (url.pathname === '/api/sites/s_1/forms/turnstile' && method === 'GET') return json(status)
      if (url.pathname === '/api/sites/s_1/forms/turnstile/preview') {
        return json({
          confirm: 'c1', account_id: 'cf_1', account_label: 'Demo Cloudflare', action: 'create_widget',
          widget_name: 'ZeroStack 1', widget_sitekey: '', new_widget: true, old_domains: [], new_domains: ['site.example.com'],
          added_domains: ['site.example.com'], removed_domains: [],
        })
      }
      if (url.pathname === '/api/sites/s_1/forms/turnstile/apply') return applyAnswer()
      if (url.pathname === '/api/sites/s_1/forms/turnstile/test') return testAnswer()
      if (url.pathname === '/api/sites/s_1/forms' && method === 'PUT') return json(makeForms({ turnstile_site_key: body?.settings?.turnstile_site_key ?? '', turnstile_secret_set: true }))
      return json({ error: { code: 'request.not_found' } }, 404)
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function show(forms = makeForms()) {
  const onClose = vi.fn()
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>
            <SheetStackProvider>
              <TurnstileSheet site={site} forms={forms} open onClose={onClose} />
            </SheetStackProvider>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  return onClose
}

it('previews the shared widget, asks once and applies it with the confirm token', async () => {
  const onClose = show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Turnstile protection' }))
  expect(await sheet.findByText('Connected account: Demo Cloudflare')).toBeInTheDocument()
  fireEvent.click(sheet.getByRole('button', { name: 'Preview setup' }))
  expect(await sheet.findByRole('region', { name: 'What will change' })).toHaveTextContent('ZeroStack 1')
  expect(sheet.getByText('Added: site.example.com')).toBeInTheDocument()
  fireEvent.click(sheet.getByRole('button', { name: 'Use this widget' }))
  const confirm = await screen.findByRole('alertdialog')
  expect(within(confirm).getByText('Use Turnstile widget ZeroStack 1?')).toBeInTheDocument()
  fireEvent.click(within(confirm).getByRole('button', { name: 'Use this widget' }))
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(calls.find((c) => c.path === '/api/sites/s_1/forms/turnstile/apply')?.body).toEqual({ confirm: 'c1' })
  expect(await screen.findByText('Turnstile is on.')).toBeInTheDocument()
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
