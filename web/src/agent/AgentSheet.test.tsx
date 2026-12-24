import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { SheetStackProvider } from '@/components/sheets'
import { TooltipProvider } from '@/components/ui/tooltip'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { AgentProvider, useAgent } from './AgentSheet'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

let providers: { id: string; kind: string; name: string; state: string }[] = []
let providerCalls = 0

function OpenButton({ siteId }: { siteId?: string }) {
  const { openAgent } = useAgent()
  return (
    <button type="button" onClick={() => openAgent(siteId)}>
      open agent
    </button>
  )
}

function renderAgent(siteId?: string) {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <MemoryRouter initialEntries={['/']}>
            <SheetStackProvider>
              <TooltipProvider delayDuration={300}>
                <AgentProvider>
                  <Routes>
                    <Route path="/" element={<OpenButton siteId={siteId} />} />
                    <Route path="/settings/:section" element={<p>settings page</p>} />
                  </Routes>
                </AgentProvider>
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
  providers = []
  providerCalls = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      const path = String(input)
      if (path === '/api/agent/providers') {
        providerCalls++
        return json({ providers })
      }
      if (path === '/api/agent/sessions') return json({ sessions: [] })
      if (path === '/api/sites') return json({ sites: [{ id: 's_1', name: 'Alpha' }] })
      return json({})
    }),
  )
})

afterEach(() => {
  vi.unstubAllGlobals()
})

it('says up front that no provider is set up, offers no session, and leads to the settings', async () => {
  renderAgent()
  fireEvent.click(screen.getByRole('button', { name: 'open agent' }))
  const sheet = await screen.findByRole('dialog', { name: 'Site agent' })
  expect(await within(sheet).findByText('No AI provider is set up yet. The agent needs one to work.')).toBeTruthy()
  expect(within(sheet).queryByRole('button', { name: 'New session' })).toBeNull()
  expect(within(sheet).queryByText('No sessions yet.', { exact: false })).toBeNull()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Go to AI settings' }))
  expect(await screen.findByText('settings page')).toBeTruthy()
})

it('opened for a site, shows the same state instead of the new-session form', async () => {
  renderAgent('s_1')
  fireEvent.click(screen.getByRole('button', { name: 'open agent' }))
  const sheet = await screen.findByRole('dialog', { name: 'Site agent' })
  expect(await within(sheet).findByRole('button', { name: 'Go to AI settings' })).toBeTruthy()
  expect(within(sheet).queryByRole('button', { name: 'Start' })).toBeNull()
})

it('goes back to normal without a reload once a provider is added: asked again when the sheet opens', async () => {
  renderAgent()
  const open = screen.getByRole('button', { name: 'open agent' })
  fireEvent.click(open)
  const sheet = await screen.findByRole('dialog', { name: 'Site agent' })
  await within(sheet).findByRole('button', { name: 'Go to AI settings' })
  const before = providerCalls
  // Closed, a provider added elsewhere, opened again.
  fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Site agent' })).toBeNull())
  providers = [{ id: 'p1', kind: 'anthropic', name: 'Anthropic', state: 'ok' }]
  fireEvent.click(open)
  const again = await screen.findByRole('dialog', { name: 'Site agent' })
  expect(await within(again).findByRole('button', { name: 'New session' })).toBeTruthy()
  expect(within(again).queryByRole('button', { name: 'Go to AI settings' })).toBeNull()
  expect(providerCalls).toBeGreaterThan(before)
})

it('a failed provider request is not taken for "none set up"', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      const path = String(input)
      if (path === '/api/agent/providers') return new Response('{"error":{"code":"internal"}}', { status: 500, headers: { 'Content-Type': 'application/json' } })
      if (path === '/api/agent/sessions') return json({ sessions: [] })
      return json({ sites: [] })
    }),
  )
  renderAgent()
  fireEvent.click(screen.getByRole('button', { name: 'open agent' }))
  const sheet = await screen.findByRole('dialog', { name: 'Site agent' })
  expect(await within(sheet).findByRole('button', { name: 'New session' })).toBeTruthy()
  expect(within(sheet).queryByRole('button', { name: 'Go to AI settings' })).toBeNull()
})
