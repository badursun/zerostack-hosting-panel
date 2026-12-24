import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SessionProvider } from '@/auth/session'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { I18nProvider } from '@/i18n/provider'
import { WhatsNewSheet } from './WhatsNewSheet'

let seen: string
let marks: number

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  seen = '0.1.0'
  marks = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const path = new URL(input, 'http://localhost').pathname
      const method = init?.method ?? 'GET'
      if (method === 'GET' && path === '/api/session') return json({ authenticated: true, csrf_token: 'x', version: 'v0.2.0', whats_new_seen: seen })
      if (method === 'POST' && path === '/api/whats-new/seen') {
        marks += 1
        seen = '0.2.0'
        return json({ whats_new_seen: seen })
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderSheet() {
  return render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient()}>
        <SessionProvider>
          <SheetStackProvider>
            <WhatsNewSheet />
          </SheetStackProvider>
        </SessionProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('opens as a sheet after an update and stores that it was seen when "Got it" closes it', async () => {
  renderSheet()
  const sheet = await screen.findByRole('dialog', { name: "What's new in v0.2.0" })
  expect(within(sheet).getAllByRole('listitem').length).toBeGreaterThanOrEqual(3)
  expect(within(sheet).getByRole('link', { name: /Full change log/ })).toHaveAttribute('href', expect.stringMatching(/\/releases\/tag\/v0\.2\.0$/))
  fireEvent.click(within(sheet).getByRole('button', { name: 'Got it' }))
  await waitFor(() => expect(marks).toBe(1))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: "What's new in v0.2.0" })).toBeNull())
})

it('counts closing with Escape as seen too, once', async () => {
  renderSheet()
  await screen.findByRole('dialog', { name: "What's new in v0.2.0" })
  fireEvent.keyDown(document, { key: 'Escape' })
  fireEvent.keyDown(document, { key: 'Escape' })
  await waitFor(() => expect(marks).toBe(1))
})

it('shows nothing when the running version was already seen', async () => {
  seen = '0.2.0'
  renderSheet()
  await waitFor(() => expect(fetch).toHaveBeenCalled())
  expect(screen.queryByRole('dialog')).toBeNull()
})
