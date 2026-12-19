import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { Site, SiteForms } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { FormsSheet } from './FormsSheet'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
const site = { id: 's_1', name: 'Site', domains: [{ name: 'site.example.com', display: 'site.example.com', primary: true }] } as Site

function makeForms(patch: Partial<SiteForms['settings']> = {}): SiteForms {
  return {
    enabled: true,
    settings: {
      recipients: ['owner@example.com'],
      subject: 'New message from {site}',
      thanks_path: '',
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
  }
}

let forms: SiteForms

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  forms = makeForms()
  vi.stubGlobal('fetch', vi.fn(async () => json(forms)))
})
afterEach(() => vi.unstubAllGlobals())

function show() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>
            <SheetStackProvider>
              <FormsSheet site={site} open onClose={vi.fn()} />
            </SheetStackProvider>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows the default subject as a placeholder in the panel language', async () => {
  show()
  fireEvent.click(await screen.findByRole('button', { name: /Settings/ }))
  const input = (await screen.findByLabelText('Subject of the e-mail')) as HTMLInputElement
  expect(input.value).toBe('')
  expect(input.placeholder).toBe('New message from {site}')
})

it('localizes the default subject placeholder in Turkish', async () => {
  localStorage.setItem('zerostack.language', 'tr')
  show()
  fireEvent.click(await screen.findByRole('button', { name: /Ayarlar/ }))
  const input = (await screen.findByLabelText('E-postanın konusu')) as HTMLInputElement
  expect(input.value).toBe('')
  expect(input.placeholder).toBe('{site} sitesinden yeni mesaj')
})

it('keeps a subject written by the owner and saves it unchanged', async () => {
  forms = makeForms({ subject: 'Hello from {site}' })
  show()
  fireEvent.click(await screen.findByRole('button', { name: /Settings/ }))
  const input = (await screen.findByLabelText('Subject of the e-mail')) as HTMLInputElement
  expect(input.value).toBe('Hello from {site}')
  fireEvent.change(input, { target: { value: 'Orders from {site}' } })
  expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
})
