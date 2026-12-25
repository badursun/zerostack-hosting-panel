import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { TooltipProvider } from '@/components/ui/tooltip'
import type { Domain, Site } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { DomainsSheet } from './DomainsSheet'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

const domain = (name: string, extra: Partial<Domain> = {}): Domain => ({
  name,
  display: name,
  primary: false,
  redirect: false,
  proxy_state: 'manual',
  tls_state: 'not_checked',
  dns_state: 'ok',
  ...extra,
})

const siteWith = (domains: Domain[], id = 's_1', name = 'Alpha'): Site => ({
  id,
  name,
  state: 'active',
  opens_on: '2026-12-19',
  expires_on: '2027-12-19',
  renewal: 'ok',
  days_left: 365,
  generation: 1,
  domains,
  created_at: 1,
  updated_at: 1,
  details_version: 'v1',
})

let others: Site[] = []
let patched: unknown = null

function stub(site: Site) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const path = String(input)
      const method = init?.method ?? 'GET'
      if (path === '/api/system') return json({ version: 'test', proxy: 'none', public_ips: ['192.0.2.10'], panel_host: 'panel.example.com', preview_host: '', domain_checks: false, max_upload: 0 })
      if (path === '/api/sites') return json({ sites: [site, ...others] })
      if (path === '/api/sites/s_1/cloudflare') return json({ configured: false, domains: [] })
      if (path === '/api/sites/s_1' && method === 'PATCH') {
        patched = JSON.parse(String(init?.body))
        return json({ site })
      }
      if (path === '/api/sites/s_1') return json({ site })
      if (path === '/api/sites/s_1/domains/check') return json({ site })
      if (path.startsWith('/api/domains/twin?')) {
        const d = new URL(path, 'http://x').searchParams.get('domain') ?? ''
        const twin = d.startsWith('www.') ? d.slice(4) : d.split('.').length === 2 ? `www.${d}` : ''
        const taken = [site, ...others].some((x) => x.domains.some((y) => y.name === twin))
        return json({ domain: d, twin, twin_display: twin, twin_free: !!twin && !taken })
      }
      return json({})
    }),
  )
}

function renderSheet(site: Site) {
  stub(site)
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>
            <SheetStackProvider>
              <TooltipProvider delayDuration={300}>
                <DomainsSheet site={site} open onClose={() => undefined} />
              </TooltipProvider>
            </SheetStackProvider>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  others = []
  patched = null
})

afterEach(() => vi.unstubAllGlobals())

it('offers www for an apex that has none, and adds it as a forwarding address', async () => {
  renderSheet(siteWith([domain('example.com', { primary: true, apex: true })]))
  expect(await screen.findByText('Visitors who type www.example.com do not reach the site yet.')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Also answer www' }))
  await waitFor(() =>
    expect(patched).toEqual({
      domains: [
        { name: 'example.com', primary: true, redirect: false },
        { name: 'www.example.com', primary: false, redirect: true },
      ],
      details_version: 'v1',
    }),
  )
})

it('does not offer www when the site has it', async () => {
  renderSheet(siteWith([domain('example.com', { primary: true, apex: true }), domain('www.example.com', { redirect: true })]))
  await screen.findByRole('list', { name: 'Addresses of this site' })
  expect(screen.queryByRole('button', { name: 'Also answer www' })).toBeNull()
})

it('does not offer www for a subdomain', async () => {
  renderSheet(siteWith([domain('shop.example.com', { primary: true })]))
  await screen.findByRole('list', { name: 'Addresses of this site' })
  expect(screen.queryByRole('button', { name: 'Also answer www' })).toBeNull()
})

it('does not offer www that belongs to another site', async () => {
  others = [siteWith([domain('www.example.com', { primary: true })], 's_2', 'Beta')]
  renderSheet(siteWith([domain('example.com', { primary: true, apex: true })]))
  await screen.findByRole('list', { name: 'Addresses of this site' })
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([p]) => String(p) === '/api/sites')).toBe(true))
  expect(screen.queryByRole('button', { name: 'Also answer www' })).toBeNull()
})

it('adds www.<apex> by hand as a forwarding address by default', async () => {
  renderSheet(siteWith([domain('example.com', { primary: true, apex: true })]))
  fireEvent.click(await screen.findByRole('button', { name: 'Add an address' }))
  fireEvent.change(await screen.findByLabelText('Subdomain'), { target: { value: 'www' } })
  await waitFor(() => expect(screen.getByLabelText('What should it do?')).toHaveTextContent('Forwards visitors to the main address'))
  expect(screen.queryByRole('checkbox', { name: /Also answer/ })).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'Add and continue' }))
  await waitFor(() => expect((patched as { domains: unknown[] } | null)?.domains).toContainEqual({ name: 'www.example.com', primary: false, redirect: true }))
})

it('adding another apex also adds its www unless switched off', async () => {
  renderSheet(siteWith([domain('shop.example.net', { primary: true })]))
  fireEvent.click(await screen.findByRole('button', { name: 'Add an address' }))
  fireEvent.click(await screen.findByLabelText('Type'))
  fireEvent.click(await screen.findByRole('option', { name: 'Another domain' }))
  fireEvent.change(await screen.findByLabelText('Domain'), { target: { value: 'example.org' } })
  expect(await screen.findByRole('checkbox', { name: /Also answer www\.example\.org/ })).toBeChecked()
  fireEvent.click(screen.getByRole('button', { name: 'Add and continue' }))
  await waitFor(() =>
    expect(patched).toMatchObject({
      domains: [
        { name: 'shop.example.net', primary: true, redirect: false },
        { name: 'example.org', primary: false, redirect: false },
        { name: 'www.example.org', primary: false, redirect: true },
      ],
    }),
  )
})
