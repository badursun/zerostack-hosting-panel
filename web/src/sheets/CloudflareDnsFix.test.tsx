import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { CloudflareDnsApplyResult, CloudflareDnsPreview, CloudflareDnsRecord } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { CloudflareDnsFix } from './CloudflareDnsFix'

const ZONE = { id: 'z1', name: 'example.com', account_id: 'cf_1', account_label: 'Production' }
const OLD: CloudflareDnsRecord = { id: 'r1', type: 'CNAME', name: 'a.example.com', content: 'old.example.net', ttl: 300, proxied: true }
const NEW: CloudflareDnsRecord = { type: 'A', name: 'a.example.com', content: '192.0.2.10', ttl: 1, proxied: false }

function previewOf(confirm: string, desiredContent = NEW.content): CloudflareDnsPreview {
  const desired = { ...NEW, content: desiredContent }
  return {
    domain: 'a.example.com',
    zone: ZONE,
    current: [OLD],
    desired: [desired],
    changes: [
      { op: 'delete', record_id: 'r1', type: 'CNAME', name: 'a.example.com', old: OLD },
      { op: 'create', type: 'A', name: 'a.example.com', new: desired },
    ],
    has_changes: true,
    confirm,
  }
}

function appliedOf(changes = previewOf('token-1').changes): CloudflareDnsApplyResult {
  return { domain: 'a.example.com', zone: ZONE, changed: true, applied: changes }
}

type ResponseSpec = { status: number; body: unknown; hold?: boolean }
let previewQueue: ResponseSpec[]
let applyQueue: ResponseSpec[]
let calls: { method: string; path: string; body?: string }[]
let release: (() => void) | null
let onClose: ReturnType<typeof vi.fn<() => void>>

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  previewQueue = []
  applyQueue = []
  calls = []
  release = null
  onClose = vi.fn()
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      calls.push({ method, path: url.pathname, body: init?.body ? String(init.body) : undefined })
      if (method === 'GET' && url.pathname === '/api/sites/s_1/cloudflare/dns/preview') {
        const next = previewQueue.shift()
        if (next) {
          return new Response(JSON.stringify(next.body), { status: next.status, headers: { 'Content-Type': 'application/json' } })
        }
        return new Response(JSON.stringify(previewOf('token-1')), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/cloudflare/dns/apply') {
        const next = applyQueue.shift() ?? { status: 200, body: appliedOf() }
        if (next.hold) {
          await new Promise<void>((resolve) => {
            release = resolve
          })
        }
        return new Response(JSON.stringify(next.body), { status: next.status, headers: { 'Content-Type': 'application/json' } })
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderFix() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <SheetStackProvider>
          <CloudflareDnsFix open siteId="s_1" domain="a.example.com" display="a.example.com" onClose={onClose} />
        </SheetStackProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows the before/after comparison and applies the confirmed plan', async () => {
  applyQueue.push({ status: 200, body: appliedOf(), hold: true })
  renderFix()
  const sheet = await screen.findByRole('dialog', { name: 'Fix DNS in Cloudflare' })
  expect(await screen.findByText('In Cloudflare now')).toBeInTheDocument()
  expect(sheet).toHaveTextContent('Zone: example.com · Production')
  expect(sheet).toHaveTextContent('After the change')
  expect(screen.getByText('old.example.net')).toBeInTheDocument()
  expect(screen.getByText('192.0.2.10')).toBeInTheDocument()
  expect(screen.getByText('TTL: automatic')).toBeInTheDocument()
  expect(screen.getByText('Proxied')).toBeInTheDocument()
  expect(screen.getByText('Delete CNAME a.example.com: old.example.net')).toBeInTheDocument()
  expect(screen.getByText('Create A a.example.com: 192.0.2.10')).toBeInTheDocument()
  expect(screen.getByText(/Records are applied directly in Cloudflare/)).toBeInTheDocument()

  fireEvent.click(screen.getByRole('button', { name: 'Apply changes' }))
  expect(await screen.findByText('Updating DNS records in Cloudflare…')).toBeInTheDocument()
  const post = calls.find((c) => c.method === 'POST')
  expect(post).toBeTruthy()
  expect(JSON.parse(post!.body!)).toEqual({ domain: 'a.example.com', confirm: 'token-1' })

  await act(async () => {
    release?.()
  })
  expect(await screen.findByText('Cloudflare DNS records were updated.')).toBeInTheDocument()
  expect(screen.getByText("The site's DNS and SSL status refreshes shortly.")).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Done' }))
  expect(onClose).toHaveBeenCalled()
})

it('shows no changes and offers no apply when records already match', async () => {
  previewQueue.push({
    status: 200,
    body: { ...previewOf('token-1'), current: [NEW], has_changes: false, changes: [] },
  })
  renderFix()
  expect(await screen.findByText('Cloudflare DNS records already match this server.')).toBeInTheDocument()
  expect(screen.getByText('Current records')).toBeInTheDocument()
  expect(screen.getByText('192.0.2.10')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Apply changes' })).toBeNull()
  expect(screen.getByRole('button', { name: 'Done' })).toBeInTheDocument()
})

it('refreshes the preview and explains when Cloudflare reports dns_changed', async () => {
  previewQueue.push({ status: 200, body: previewOf('token-1') }, { status: 200, body: previewOf('token-2', '192.0.2.20') })
  applyQueue.push(
    { status: 409, body: { error: { code: 'cloudflare.dns_changed' } } },
    { status: 200, body: appliedOf(previewOf('token-2', '192.0.2.20').changes) },
  )
  renderFix()
  expect(await screen.findByText('192.0.2.10')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Apply changes' }))
  expect(
    await screen.findByText('The DNS records in Cloudflare changed after the preview. The preview was refreshed; review the new changes and confirm again.'),
  ).toBeInTheDocument()
  expect(await screen.findByText('192.0.2.20')).toBeInTheDocument()
  await waitFor(() => expect(screen.getByRole('button', { name: 'Apply changes' })).toBeEnabled())
  fireEvent.click(screen.getByRole('button', { name: 'Apply changes' }))
  expect(await screen.findByText('Cloudflare DNS records were updated.')).toBeInTheDocument()
  const posts = calls.filter((c) => c.method === 'POST')
  expect(posts.map((c) => JSON.parse(c.body!).confirm)).toEqual(['token-1', 'token-2'])
})

it('shows the old records in red when the CNAME could not be restored', async () => {
  applyQueue.push({ status: 502, body: { error: { code: 'cloudflare.dns_restore_failed', params: { cause: 'cloudflare.api' } } } })
  renderFix()
  expect(await screen.findByText('192.0.2.10')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Apply changes' }))
  expect(await screen.findByText('The old CNAME record could not be restored. Fix the DNS record manually in Cloudflare.')).toBeInTheDocument()
  const heading = screen.getByText('Old records to enter manually in Cloudflare')
  expect(heading).toHaveClass('text-destructive')
  expect(screen.getByText('old.example.net')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
})

it('shows preview errors with permission labels and retries', async () => {
  previewQueue.push(
    { status: 422, body: { error: { code: 'cloudflare.missing_permission', params: { permission: 'dns_read' } } } },
    { status: 200, body: previewOf('token-1') },
  )
  renderFix()
  expect(await screen.findByText('The Cloudflare token is missing a permission: DNS: Read.')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText('In Cloudflare now')).toBeInTheDocument()
})

it('shows parameterised apply errors and returns to the preview on retry', async () => {
  applyQueue.push({ status: 429, body: { error: { code: 'cloudflare.rate_limited', params: { retry_after: 15 } } } })
  renderFix()
  expect(await screen.findByText('192.0.2.10')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Apply changes' }))
  expect(await screen.findByText('Cloudflare asked to wait; try again in 15 seconds.')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText('In Cloudflare now')).toBeInTheDocument()
})

it('shows that a corrected record keeps its TTL and proxy setting', async () => {
  const old: CloudflareDnsRecord = { id: 'r2', type: 'A', name: 'a.example.com', content: '198.51.100.7', ttl: 300, proxied: true }
  previewQueue.push({
    status: 200,
    body: { ...previewOf('t'), current: [old], changes: [{ op: 'update', record_id: 'r2', type: 'A', name: old.name, old, new: { ...old, content: NEW.content } }] },
  })
  renderFix()
  expect(await screen.findByText('After the change')).toBeInTheDocument()
  expect(screen.getAllByText('TTL: 300')).toHaveLength(2)
  expect(screen.getAllByText('Proxied')).toHaveLength(2)
})
