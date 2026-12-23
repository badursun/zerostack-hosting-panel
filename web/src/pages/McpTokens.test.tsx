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
import { McpTokens, claudeCommand } from './McpTokens'

const endpoint = 'https://panel.example.com/mcp'
const secret = 'zs_mcp_t_9_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG'
let tokens: McpToken[]
let requests: { method: string; url: string; body?: unknown }[]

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

it('creates a token from a preset and shows the secret once with the Claude Code command', async () => {
  show()
  fireEvent.click(await screen.findByRole('button', { name: 'New token' }))
  const sheet = await screen.findByRole('dialog', { name: 'New token' })
  fireEvent.change(within(sheet).getByLabelText(/^Name/), { target: { value: 'Claude Code laptop 2' } })
  await chooseOption(within(sheet).getByLabelText('Access'), 'Operator: everything MCP allows')
  await chooseOption(within(sheet).getByLabelText('Expires'), 'Never')
  expect(within(sheet).getByText(/stays valid until you revoke it/)).toBeInTheDocument()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Create token' }))
  expect(await within(sheet).findByText('Copy the token now')).toBeInTheDocument()
  expect(within(sheet).getByText(secret)).toBeInTheDocument()
  expect(within(sheet).getByText(claudeCommand(endpoint, secret))).toBeInTheDocument()
  const post = requests.find((r) => r.method === 'POST')!
  expect(post.body).toEqual({ name: 'Claude Code laptop 2', scopes: ['read', 'content', 'publish', 'lifecycle'], sites: [], expires_in_days: null, confirm_publish: false })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Done' }))
  await waitFor(() => expect(screen.queryByText(secret)).not.toBeInTheDocument())
})

it('limits a token to chosen sites and custom access, with confirmation before publishing', async () => {
  show()
  fireEvent.click(await screen.findByRole('button', { name: 'New token' }))
  const sheet = await screen.findByRole('dialog', { name: 'New token' })
  fireEvent.change(within(sheet).getByLabelText(/^Name/), { target: { value: 'Cafe editor' } })
  await chooseOption(within(sheet).getByLabelText('Access'), 'Choose')
  expect(within(sheet).getByRole('checkbox', { name: /^Read/ })).toBeDisabled()
  fireEvent.click(within(sheet).getByRole('checkbox', { name: /^Publish/ }))
  await chooseOption(within(sheet).getByLabelText('Sites'), 'Only the sites I choose')
  const create = within(sheet).getByRole('button', { name: 'Create token' })
  expect(create).toBeDisabled()
  fireEvent.click(await within(sheet).findByRole('checkbox', { name: 'Harbour Cafe' }))
  fireEvent.click(within(sheet).getByRole('checkbox', { name: /^Confirm before publishing/ }))
  fireEvent.click(create)
  await within(sheet).findByText('Copy the token now')
  expect(requests.find((r) => r.method === 'POST')!.body).toEqual({ name: 'Cafe editor', scopes: ['read', 'publish'], sites: ['s_b'], expires_in_days: 90, confirm_publish: true })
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
