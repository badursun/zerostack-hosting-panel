import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { CloudflareOriginCertificate, CloudflareSiteStatus } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { formatTimestampDate } from '@/lib/format'
import { CloudflareCertificate } from './CloudflareCertificate'

const EXPIRES = Date.UTC(2027, 0, 15, 12)
const ISSUED: CloudflareOriginCertificate = {
  hosts: ['a.example.com'],
  uncovered: ['b.example.com'],
  expires_at: EXPIRES,
  created_at: 1_766_000_000_000,
}

let calls: { method: string; path: string }[]
let holdNext: boolean
let release: (() => void) | null
let failNext: { status: number; code: string; params?: Record<string, string | number> } | null
let issued: CloudflareOriginCertificate

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  holdNext = false
  release = null
  failNext = null
  issued = ISSUED
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      calls.push({ method, path: url.pathname })
      if (url.pathname === '/api/sites/s_1/cloudflare/certificate') {
        if (holdNext) {
          holdNext = false
          await new Promise<void>((resolve) => {
            release = resolve
          })
        }
        if (failNext) {
          const failure = failNext
          failNext = null
          return new Response(JSON.stringify({ error: { code: failure.code, params: failure.params } }), {
            status: failure.status,
            headers: { 'Content-Type': 'application/json' },
          })
        }
        if (method === 'POST') {
          return new Response(JSON.stringify(issued), { status: 201, headers: { 'Content-Type': 'application/json' } })
        }
        if (method === 'DELETE') {
          return new Response(JSON.stringify({ removed: true }), { status: 200, headers: { 'Content-Type': 'application/json' } })
        }
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function makeStatus(patch: Partial<CloudflareSiteStatus> = {}): CloudflareSiteStatus {
  return {
    configured: true,
    auto_purge: false,
    certificate_available: true,
    domains: [
      {
        domain: 'a.example.com',
        zone_found: true,
        zone_id: 'z1',
        zone_name: 'example.com',
        account_label: 'Production',
        proxied: true,
        ssl_mode: 'full',
        warnings: [],
      },
    ],
    missing_permissions: [],
    account_problems: [],
    ...patch,
  }
}

function renderCertificate(status: CloudflareSiteStatus) {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <SheetStackProvider>
          <CloudflareCertificate siteId="s_1" status={status} />
        </SheetStackProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('is hidden when the installation has no web server for a certificate', () => {
  renderCertificate(makeStatus({ certificate_available: false }))
  expect(screen.queryByText('Server certificate')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Create' })).toBeNull()
})

it('creates a certificate in a stepped sheet: what happens, progress, result', async () => {
  renderCertificate(makeStatus())
  expect(screen.getByText('Server certificate')).toBeInTheDocument()
  expect(screen.getByText(/Not created/)).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Create' }))

  const sheet = await screen.findByRole('dialog', { name: 'Create server certificate' })
  expect(sheet).toHaveTextContent('Domains to cover')
  expect(sheet).toHaveTextContent('a.example.com')
  expect(sheet).toHaveTextContent('The certificate is valid only between Cloudflare and this server.')
  expect(sheet).toHaveTextContent('Set SSL mode to Full (strict) in the Cloudflare dashboard.')

  holdNext = true
  fireEvent.click(screen.getByRole('button', { name: 'Create certificate' }))
  expect(await screen.findByText(/Requesting the certificate from Cloudflare/)).toBeInTheDocument()
  expect(screen.getByText('This can take up to 20 seconds. Keep this sheet open.')).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sites/s_1/cloudflare/certificate')).toBe(true)

  await act(async () => {
    release?.()
  })
  expect(await screen.findByText('Server certificate is ready.')).toBeInTheDocument()
  expect(screen.getByText('Covers a.example.com')).toBeInTheDocument()
  expect(screen.getByText(`Expires ${formatTimestampDate('en', EXPIRES)}`)).toBeInTheDocument()
  expect(screen.getByText('Not covered: b.example.com')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Done' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Create server certificate' })).toBeNull())
})

it('shows an existing certificate with its warnings and renews it', async () => {
  renderCertificate(
    makeStatus({
      certificate: {
        hosts: ['a.example.com'],
        uncovered: ['b.example.com'],
        expires_at: EXPIRES,
        created_at: 1_766_000_000_000,
        renew_error: 'cloudflare.api',
      },
    }),
  )
  expect(screen.getByText('Covers a.example.com')).toBeInTheDocument()
  expect(screen.getByText(`Expires ${formatTimestampDate('en', EXPIRES)}`)).toBeInTheDocument()
  expect(screen.getByText('Not covered: b.example.com')).toBeInTheDocument()
  expect(screen.getByText('Automatic renewal failed: Cloudflare returned an error.')).toBeInTheDocument()

  fireEvent.click(screen.getByRole('button', { name: 'Renew' }))
  const sheet = await screen.findByRole('dialog', { name: 'Renew server certificate' })
  expect(sheet).toHaveTextContent('If the new certificate cannot be used, the current one stays in service.')
  fireEvent.click(screen.getByRole('button', { name: 'Renew certificate' }))
  expect(await screen.findByText('Server certificate renewed.')).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sites/s_1/cloudflare/certificate')).toBe(true)
})

it('removes the certificate after explaining what happens', async () => {
  renderCertificate(makeStatus({ certificate: { ...ISSUED, uncovered: [] } }))
  fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
  const sheet = await screen.findByRole('dialog', { name: 'Remove server certificate' })
  expect(sheet).toHaveTextContent('The certificate is valid only between Cloudflare and this server.')
  expect(sheet).toHaveTextContent('After removal, the web server will obtain its own certificate for this site automatically.')
  expect(sheet).toHaveTextContent('If the SSL mode at Cloudflare is Full (strict), visitors may see an error')

  holdNext = true
  fireEvent.click(screen.getByRole('button', { name: 'Remove certificate' }))
  expect(await screen.findByText('Removing the certificate and updating the web server…')).toBeInTheDocument()
  expect(calls.some((c) => c.method === 'DELETE' && c.path === '/api/sites/s_1/cloudflare/certificate')).toBe(true)

  await act(async () => {
    release?.()
  })
  expect(await screen.findByText('Server certificate removed.')).toBeInTheDocument()
  expect(screen.getByText('The web server will now obtain its own certificate for this site.')).toBeInTheDocument()
})

it('translates certificate errors and lets the user try again', async () => {
  failNext = { status: 422, code: 'cloudflare.missing_permission', params: { permission: 'ssl_edit' } }
  renderCertificate(makeStatus())
  fireEvent.click(screen.getByRole('button', { name: 'Create' }))
  await screen.findByRole('dialog', { name: 'Create server certificate' })
  fireEvent.click(screen.getByRole('button', { name: 'Create certificate' }))
  expect(await screen.findByText('The Cloudflare token is missing a permission: SSL and Certificates: Edit.')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(screen.getByRole('button', { name: 'Create certificate' })).toBeInTheDocument()
})

it('blocks creating when no domain is proxied through Cloudflare', async () => {
  const status = makeStatus({
    domains: [
      {
        domain: 'direct.example.com',
        zone_found: true,
        zone_id: 'z1',
        zone_name: 'example.com',
        account_label: 'Production',
        proxied: false,
        ssl_mode: 'full',
        warnings: [],
      },
    ],
  })
  renderCertificate(status)
  fireEvent.click(screen.getByRole('button', { name: 'Create' }))
  const sheet = await screen.findByRole('dialog', { name: 'Create server certificate' })
  expect(sheet).toHaveTextContent('No domain of this site is proxied through Cloudflare.')
  expect(screen.getByRole('button', { name: 'Create certificate' })).toBeDisabled()
})
