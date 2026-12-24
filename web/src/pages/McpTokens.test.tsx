import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { TooltipProvider } from '@/components/ui/tooltip'
import type { McpToken } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { chooseOption } from '@/test/choose'
import { ToastProvider } from '@/ui/toast'
import { McpTokens, clientSnippets, freeName } from './McpTokens'
import type { McpConfirmation } from './McpConfirmations'

const endpoint = 'https://panel.example.com/mcp'
const secret = 'zs_mcp_t_9_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG'
let tokens: McpToken[]
let requests: { method: string; url: string; body?: unknown }[]
let confirmations: McpConfirmation[]

const token = (over: Partial<McpToken>): McpToken => ({
  id: 't_1',
  name: 'Claude Code laptop',
  scopes: ['read', 'content'],
  sites: [],
  confirm_publish: false,
  created_at: 1_798_000_000_000,
  expires_at: 1_805_776_000_000,
  last_used_at: null,
  last_used_ip: '',
  hint: 'zs_mcp_t_1_••••',
  state: 'active',
  ...over,
})

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  requests = []
  confirmations = []
  tokens = [
    token({}),
    token({ id: 't_2', name: 'Build robot', scopes: ['read', 'content', 'publish', 'lifecycle'], sites: ['s_a'], expires_at: null, confirm_publish: true, last_used_at: 1_798_000_100_000 }),
    token({ id: 't_3', name: 'Old one', state: 'expired' }),
  ]
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET'
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      requests.push({ method, url: input, body })
      const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { 'Content-Type': 'application/json' } })
      if (input === '/api/sites') return json({ sites: [{ id: 's_a', name: 'Cedar Gallery', domains: [] }, { id: 's_b', name: 'Harbour Cafe', domains: [] }] })
      if (input === '/api/mcp/tokens' && method === 'GET') return json({ endpoint, tokens })
      if (input === '/api/mcp/confirmations') return json({ confirmations })
      if (input.startsWith('/api/mcp/confirmations/')) {
        const c = confirmations.find((x) => input.includes(x.id))!
        c.state = input.endsWith('/confirm') ? 'done' : 'rejected'
        return json({ confirmation: c })
      }
      if (input === '/api/mcp/tokens' && method === 'POST') {
        const created = token({ id: 't_9', name: body.name, scopes: body.scopes, sites: body.sites, expires_at: body.expires_in_days ? 1 : null, confirm_publish: body.confirm_publish })
        tokens = [...tokens, created]
        return json({ token: created, secret, endpoint }, 201)
      }
      if (input.startsWith('/api/mcp/tokens/') && method === 'DELETE') {
        tokens = tokens.filter((t) => !input.endsWith(t.id))
        return json({ revoked: true })
      }
      return json({ error: { code: 'not_found', params: {} } }, 404)
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function show() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <TooltipProvider>
          <ToastProvider>
            <SheetStackProvider>
              <MemoryRouter>
                <McpTokens />
              </MemoryRouter>
            </SheetStackProvider>
          </ToastProvider>
        </TooltipProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('lists tokens with their access in words, their sites and their state', async () => {
  show()
  const list = await screen.findByRole('list', { name: 'Tokens' })
  const rows = within(list).getAllByRole('listitem')
  expect(rows).toHaveLength(3)
  expect(rows[0]).toHaveTextContent('Read, Content · All sites')
  expect(rows[0]).toHaveTextContent('Not used yet')
  expect(rows[1]).toHaveTextContent('Read, Content, Publish, Suspend and resume · Cedar Gallery · Confirm before publishing')
  expect(rows[1]).toHaveTextContent('Never expires')
  expect(rows[2]).toHaveTextContent('Expired')
  expect(screen.getByText(endpoint)).toBeInTheDocument()
  // One primary action on the screen.
  expect(screen.getAllByRole('button').filter((b) => b.dataset.variant === 'default')).toHaveLength(1)
})

it('connects a client in one click with full management, and shows each client its snippet once', async () => {
  show()
  fireEvent.click(await screen.findByRole('button', { name: 'Connect an AI client' }))
  const sheet = await screen.findByRole('dialog', { name: 'Connect an AI client' })
  // Nothing to fill in: the defaults are under Advanced, closed.
  expect(within(sheet).getByText('Advanced').closest('details')).not.toHaveAttribute('open')
  fireEvent.click(within(sheet).getByRole('button', { name: 'Connect' }))
  expect(await within(sheet).findByText(/shown only this once/)).toBeInTheDocument()
  const post = requests.find((r) => r.method === 'POST')!.body as Record<string, unknown>
  expect(post).toMatchObject({ scopes: ['read', 'content', 'publish', 'lifecycle'], sites: [], expires_in_days: 90, confirm_publish: false })
  expect(String(post.name)).toMatch(/^Claude, /)
  const snippets = clientSnippets(endpoint, secret)
  expect(within(sheet).getByText(snippets.code)).toBeInTheDocument()
  fireEvent.click(within(sheet).getByRole('tab', { name: 'Cursor' }))
  expect(within(sheet).getByRole('tab', { name: 'Cursor' })).toHaveAttribute('aria-selected', 'true')
  expect(within(sheet).getByText((_, el) => el?.tagName === 'PRE' && el.textContent === snippets.cursor)).toBeInTheDocument()
  expect(JSON.parse(snippets.cursor).mcpServers.zerostack.headers.Authorization).toBe(`Bearer ${secret}`)
  fireEvent.click(within(sheet).getByRole('tab', { name: 'Claude Desktop' }))
  expect(JSON.parse(snippets.desktop).mcpServers.zerostack.args).toContain(endpoint)
  // The stdio bridge never takes the token on its command line; it reads a private file.
  fireEvent.click(within(sheet).getByRole('tab', { name: 'Other (stdio)' }))
  expect(snippets.stdio).toContain('--token-file ~/.config/zerostack/mcp-token')
  expect(snippets.stdio.split('\n').at(-1)).not.toContain(secret)
  expect(within(sheet).getByRole('link', { name: /MCP stdio bridge guide/ })).toBeInTheDocument()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Done' }))
  await waitFor(() => expect(screen.queryByText(snippets.code)).not.toBeInTheDocument())
})

it('limits a token under Advanced: custom access, chosen sites, confirmation before publishing', async () => {
  show()
  fireEvent.click(await screen.findByRole('button', { name: 'Connect an AI client' }))
  const sheet = await screen.findByRole('dialog', { name: 'Connect an AI client' })
  fireEvent.click(within(sheet).getByText('Advanced'))
  fireEvent.change(within(sheet).getByLabelText(/^Name/), { target: { value: 'Cafe editor' } })
  await chooseOption(within(sheet).getByLabelText('Access'), 'Choose')
  expect(within(sheet).getByRole('checkbox', { name: /^Read/ })).toBeDisabled()
  fireEvent.click(within(sheet).getByRole('checkbox', { name: /^Publish/ }))
  await chooseOption(within(sheet).getByLabelText('Sites'), 'Only the sites I choose')
  const connect = within(sheet).getByRole('button', { name: 'Connect' })
  expect(connect).toBeDisabled()
  fireEvent.click(await within(sheet).findByRole('checkbox', { name: 'Harbour Cafe' }))
  fireEvent.click(within(sheet).getByRole('checkbox', { name: /^Confirm before publishing/ }))
  fireEvent.click(connect)
  await within(sheet).findByText(/shown only this once/)
  expect(requests.find((r) => r.method === 'POST')!.body).toEqual({ name: 'Cafe editor', scopes: ['read', 'publish'], sites: ['s_b'], expires_in_days: 90, confirm_publish: true })
})

it('lists changes waiting for confirmation and publishes one', async () => {
  confirmations = [
    { id: 'c_1', token_id: 't_2', token_name: 'Build robot', tool: 'write_file', site: 's_a', summary: { site: 's_a', path: '/index.html', content: { bytes: 2048 } }, state: 'waiting', created_at: 1_798_000_000_000, decided_at: null, result: null },
  ]
  show()
  const waiting = await screen.findByRole('region', { name: 'Waiting for your confirmation' })
  expect(within(waiting).getByText('write a file on Cedar Gallery')).toBeInTheDocument()
  expect(within(waiting).getByText('path: /index.html · content: 2048 B')).toBeInTheDocument()
  fireEvent.click(within(waiting).getByRole('button', { name: 'Publish' }))
  await waitFor(() => expect(requests.some((r) => r.method === 'POST' && r.url === '/api/mcp/confirmations/c_1/confirm')).toBe(true))
})

it('revokes a token from its menu after a confirmation', async () => {
  show()
  fireEvent.keyDown(await screen.findByRole('button', { name: 'Actions for Build robot' }), { key: 'Enter' })
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Revoke' }))
  const dialog = await screen.findByRole('alertdialog', { name: 'Revoke this token?' })
  fireEvent.click(within(dialog).getByRole('button', { name: 'Revoke' }))
  await waitFor(() => expect(screen.queryByText('Build robot')).not.toBeInTheDocument())
  expect(requests.some((r) => r.method === 'DELETE' && r.url === '/api/mcp/tokens/t_2')).toBe(true)
})

it('numbers the dated default name when a token already has it', () => {
  expect(freeName('Claude, Dec 25', [])).toBe('Claude, Dec 25')
  expect(freeName('Claude, Dec 25', ['claude, dec 25'])).toBe('Claude, Dec 25 (2)')
  expect(freeName('Claude, Dec 25', ['Claude, Dec 25', 'Claude, Dec 25 (2)', 'Other'])).toBe('Claude, Dec 25 (3)')
})
