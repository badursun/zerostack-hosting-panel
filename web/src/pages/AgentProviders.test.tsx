import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, expect, it } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { AddProvider, TodayLine, type AgentProvider } from './AgentProviders'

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
