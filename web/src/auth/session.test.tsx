import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import { getBusinessTimeZone, setBusinessTimeZone, todayISO } from '@/lib/format'
import { SessionProvider, useSession } from './session'

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  setBusinessTimeZone(undefined)
})

function Day() {
  const { session } = useSession()
  return <output data-testid="day">{session ? todayISO() : 'loading'}</output>
}

it('uses the business time zone sent by the session for calendar days', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-12-22T00:30:00Z')) // UTC/Istanbul: 22 Dec, Honolulu: 21 Dec
  vi.stubGlobal(
    'fetch',
    vi.fn(
      async () =>
        new Response(JSON.stringify({ authenticated: true, username: 'admin', csrf_token: 'tok', business_timezone: 'Pacific/Honolulu' }), {
          headers: { 'Content-Type': 'application/json' },
        }),
    ),
  )
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SessionProvider>
        <Day />
      </SessionProvider>
    </QueryClientProvider>,
  )
  await waitFor(() => expect(screen.getByTestId('day')).toHaveTextContent('2026-12-21'))
  expect(getBusinessTimeZone()).toBe('Pacific/Honolulu')
})
