import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { updateInfo } from '@/test/update-fixtures'
import { UpdateIndicator } from './UpdateIndicator'

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
})
afterEach(() => vi.unstubAllGlobals())

function renderIndicator() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter>
          <UpdateIndicator />
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows a quiet link to the update page when a new version is offered', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      new Response(JSON.stringify(updateInfo({ available: true, available_reason: '' })), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    ),
  )
  renderIndicator()
  const link = await screen.findByRole('link', { name: 'New version available: v0.2.0' })
  expect(link).toHaveAttribute('href', '/settings/update')
  expect(link).toHaveTextContent('New version')
  expect(link).toHaveTextContent('v0.2.0')
})

it('stays out of the header when there is no update', async () => {
  const fetchMock = vi.fn(async () =>
    new Response(JSON.stringify(updateInfo({ available: false, available_reason: 'update.not_newer' })), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  )
  vi.stubGlobal('fetch', fetchMock)
  renderIndicator()
  await waitFor(() => expect(fetchMock).toHaveBeenCalled())
  expect(screen.queryByRole('link')).toBeNull()
})
