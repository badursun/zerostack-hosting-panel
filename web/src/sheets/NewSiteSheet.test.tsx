import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useDashboard, useSiteHealth } from '@/api/hooks'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { SheetStackProvider } from '@/components/sheets'
import { TooltipProvider } from '@/components/ui/tooltip'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { NewSiteSheet } from './NewSiteSheet'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

/** Shows the numbers the start page and the health strip draw, to see that they refresh at once. */
function Probe() {
  const dashboard = useDashboard()
  const health = useSiteHealth()
  return (
    <>
      <output data-testid="dashboard-sites">{dashboard.data?.sites.total ?? 'loading'}</output>
      <output data-testid="health-sites">{health.data?.summary.total ?? 'loading'}</output>
    </>
  )
}

let created = false

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  created = false
  const site = {
    id: 's_1', name: 'Alpha', state: 'active', opens_on: '2026-12-19', expires_on: '2027-12-19',
    renewal: 'ok', days_left: 365, generation: 1, created_at: 1, updated_at: 1, owner_email: '', owner_notice: false,
    domains: [{ name: 'alpha.example.com', display: 'alpha.example.com', primary: true, redirect: false, proxy_state: 'applied', tls_state: 'pending' }],
  }
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const path = String(input)
      const method = init?.method ?? 'GET'
      if (path === '/api/sites' && method === 'GET') return json({ sites: [] })
      if (path === '/api/system') return json({ version: 'test', proxy: 'none', public_ips: [], panel_host: 'panel.example.com', preview_host: '', domain_checks: false, max_upload: 0 })
      if (path === '/api/git/accounts') return json({ accounts: [] })
      if (path === '/api/cloudflare/accounts') return json({ accounts: [] })
      if (path === '/api/dashboard') {
        const total = created ? 1 : 0
        return json({ sites: { total, active: total, due_soon: 0, expired: 0 }, events: [], traffic: { requests: 0, bytes: 0, errors: 0, series: [] }, server: { disk_used: 0, disk_total: 0 }, ending: [] })
      }
      if (path === '/api/health/sites') {
        const total = created ? 1 : 0
        return json({ summary: { total, fine: total, attention: 0, neutral: 0, red: 0, yellow: 0 }, sites: [], checking: false })
      }
      if (path === '/api/sites/from-url' && method === 'POST') {
        created = true
        return json({ site, report: { files: 1, bytes: 10, skipped: {}, skipped_total: 0 } })
      }
      if (path === '/api/sites/s_1/domains/check') return json({ site })
      return json({ error: { code: 'request.not_found' } })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

it('refreshes the start page and site health at once after creating a site', async () => {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter>
            <SheetStackProvider>
              <TooltipProvider delayDuration={300}>
                <Probe />
                <NewSiteSheet open onClose={vi.fn()} />
              </TooltipProvider>
            </SheetStackProvider>
          </MemoryRouter>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  await waitFor(() => expect(screen.getByTestId('dashboard-sites')).toHaveTextContent('0'))
  await waitFor(() => expect(screen.getByTestId('health-sites')).toHaveTextContent('0'))
  fireEvent.change(screen.getByLabelText(/Site name/), { target: { value: 'Alpha' } })
  fireEvent.change(screen.getByLabelText(/^Domain/), { target: { value: 'alpha.example.com' } })
  fireEvent.click(screen.getByRole('radio', { name: 'From a URL' }))
  fireEvent.change(screen.getByLabelText('From a URL'), { target: { value: 'https://example.com/site.zip' } })
  fireEvent.click(screen.getByRole('button', { name: 'Create site' }))
  await waitFor(() => expect(screen.getByTestId('dashboard-sites')).toHaveTextContent('1'))
  await waitFor(() => expect(screen.getByTestId('health-sites')).toHaveTextContent('1'))
})
