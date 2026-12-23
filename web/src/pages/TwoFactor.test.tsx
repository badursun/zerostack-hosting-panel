import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { TwoFactorNotice } from './TwoFactor'

let state: { enabled: boolean; recovery_left: number }

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(state), { headers: { 'Content-Type': 'application/json' } })))
})
afterEach(() => vi.unstubAllGlobals())

function show() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>
          <TwoFactorNotice />
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('warns on the overview when two or fewer recovery codes are left', async () => {
  state = { enabled: true, recovery_left: 2 }
  show()
  expect(await screen.findByText('Only 2 recovery codes are left for two-factor sign-in. Make new ones before you run out.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'New recovery codes' })).toHaveAttribute('href', '/settings/security')
})

it('says nothing with enough codes or when it is off', async () => {
  for (const s of [{ enabled: true, recovery_left: 3 }, { enabled: false, recovery_left: 0 }]) {
    state = s
    show()
    await waitFor(() => expect(vi.mocked(fetch)).toHaveBeenCalled())
    expect(screen.queryByText(/recovery code/)).toBeNull()
  }
})
