import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { SheetStackProvider } from '@/components/sheets'
import { TooltipProvider } from '@/components/ui/tooltip'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { AddProvider, AgentProviders, TodayLine, type AgentProvider } from './AgentProviders'

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('zerostack.language', 'en')
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.setPointerCapture ??= () => undefined
  Element.prototype.releasePointerCapture ??= () => undefined
  Element.prototype.scrollIntoView ??= () => undefined
})

const provider = (over: Partial<AgentProvider>): AgentProvider => ({
  id: 'ap_1',
  kind: 'anthropic',
  name: 'Anthropic',
  key_hint: '••••1234',
  state: 'ok',
  checked_at: 0,
  limits: { tokens_per_day: 0, usd_per_day: 0 },
  today: { tokens: 0, usd: 0, unpriced_calls: 0 },
  prices: {},
  wires: {},
  created_at: 0,
  ...over,
})

const line = (p: AgentProvider) => {
  render(
    <I18nProvider>
      <TodayLine provider={p} />
    </I18nProvider>,
  )
}

it('shows today against the limits, estimated where the vendor reports no cost', () => {
  line(provider({ limits: { tokens_per_day: 200000, usd_per_day: 2 }, today: { tokens: 50000, usd: 0.5, unpriced_calls: 0 } }))
  expect(screen.getByText('Today: 50,000 of 200,000 tokens (25%) · about $0.50 (estimated), 25% of $2.00')).toBeTruthy()
})

it('says the vendor reported amount plainly, tiny amounts as less than a cent, and calls without a price', () => {
  line(provider({ kind: 'opencode', today: { tokens: 1200, usd: 0.004, unpriced_calls: 2 } }))
  expect(screen.getByText('Today: 1,200 tokens · less than $0.01')).toBeTruthy()
  expect(screen.getByText('2 calls without a known price are not in the amount.')).toBeTruthy()
})

// One account per vendor: an added vendor is listed but cannot be chosen; the first free one is.
it('the add picker shows an added vendor as added and does not let it be chosen', async () => {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient()}>
        <ToastProvider>
          <AddProvider taken={new Set(['anthropic'])} onAdded={() => undefined} />
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  const trigger = screen.getByRole('combobox', { name: 'Vendor' })
  expect(trigger.textContent).toContain('OpenAI')
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false })
  fireEvent.keyDown(trigger, { key: 'Enter' })
  const added = await screen.findByRole('option', { name: 'Anthropic · added' })
  expect(added.getAttribute('aria-disabled')).toBe('true')
  expect(screen.getByRole('option', { name: 'OpenAI' }).getAttribute('aria-disabled')).toBeNull()
  fireEvent.click(added)
  await waitFor(() => expect(trigger.textContent).toContain('OpenAI'))
})

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

afterEach(() => {
  vi.unstubAllGlobals()
})

function renderList() {
  resetLayerStack()
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <SheetStackProvider>
            <TooltipProvider delayDuration={300}>
              <AgentProviders />
            </TooltipProvider>
          </SheetStackProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('with every vendor added, Add provider is off and says why', async () => {
  const all = ['anthropic', 'openai', 'opencode'].map((kind, i) => provider({ id: `ap_${i}`, kind: kind as AgentProvider['kind'], name: kind }))
  vi.stubGlobal('fetch', vi.fn(async () => json({ providers: all })))
  renderList()
  expect(await screen.findByText("All providers are added. To use another key, change it in that provider's entry.")).toBeTruthy()
  const add = screen.getByRole('button', { name: 'Add provider' }) as HTMLButtonElement
  expect(add.disabled).toBe(true)
  expect(add.getAttribute('aria-describedby')).toBe('agent-providers-all-added')
})

it('a vendor added meanwhile in another window: the 409 reads the list again, and the picker marks it', async () => {
  let listed: AgentProvider[] = []
  let lists = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      if (String(input) === '/api/agent/providers' && (init?.method ?? 'GET') === 'GET') {
        lists++
        return json({ providers: listed })
      }
      if (String(input) === '/api/agent/providers') return json({ error: { code: 'agent.provider_exists' } }, 409)
      return json({})
    }),
  )
  renderList()
  fireEvent.click(await screen.findByRole('button', { name: 'Add provider' }))
  const dialog = await screen.findByRole('dialog', { name: 'Add provider' })
  // Another window adds Anthropic now; this one still offers it.
  listed = [provider({ id: 'ap_other' })]
  const before = lists
  fireEvent.change(dialog.querySelector('#agent-provider-key') as HTMLInputElement, { target: { value: 'sk-ant-test-12345678' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save and test' }))
  expect(await screen.findByText('This vendor is already added. To use another key, set a new API key in its entry.')).toBeTruthy()
  await waitFor(() => expect(lists).toBeGreaterThan(before))
  await waitFor(() => expect(screen.getByRole('combobox', { name: 'Vendor' }).textContent).toContain('Anthropic · added'))
  expect((screen.getByRole('button', { name: 'Save and test' }) as HTMLButtonElement).disabled).toBe(true)
  // Picking another vendor clears the error about the old one.
  fireEvent.click(screen.getByRole('combobox', { name: 'Vendor' }))
  fireEvent.click(await screen.findByRole('option', { name: 'OpenAI' }))
  await waitFor(() => expect(screen.queryByText('This vendor is already added. To use another key, set a new API key in its entry.')).toBeNull())
})

it('a models list that fails shows the error and Try again in its sheet, not an endless skeleton', async () => {
  let modelCalls = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      const url = String(input)
      if (url === '/api/agent/providers') return json({ providers: [provider({ kind: 'opencode', name: 'OpenCode Go' })] })
      if (url === '/api/agent/providers/ap_1/models') {
        modelCalls++
        if (modelCalls === 1) return json({ error: { code: 'agent.failed' } }, 502)
        return json({ models: [{ id: 'kimi-k3', name: 'Kimi K3', context: 0, max_output: 0, tools: true, reasoning: false, images: false, price: null, wire: 'chat' }] })
      }
      return json({})
    }),
  )
  renderList()
  fireEvent.click(await screen.findByRole('button', { name: 'Open OpenCode Go' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Models and prices' }))
  const sheet = await screen.findByRole('dialog', { name: 'Models of OpenCode Go' })
  const retry = await within(sheet).findByRole('button', { name: 'Try again' })
  expect(within(sheet).getByRole('alert')).toBeTruthy()
  fireEvent.click(retry)
  expect(await within(sheet).findByText('Kimi K3')).toBeTruthy()
  expect(within(sheet).queryByRole('button', { name: 'Try again' })).toBeNull()
})
