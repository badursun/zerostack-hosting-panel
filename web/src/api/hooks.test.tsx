import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { PropsWithChildren } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { useSite } from './hooks'

function wrapperFor() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return ({ children }: PropsWithChildren) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

afterEach(() => vi.unstubAllGlobals())

it('encodes the site id in the path and rejects a different site id', async () => {
  const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ site: { id: 's_other', name: 'Other' } }), {
    headers: { 'Content-Type': 'application/json' },
  }))
  vi.stubGlobal('fetch', fetchMock)
  const id = 's_a/files/raw?path=/x.json'
  const { result } = renderHook(() => useSite(id), { wrapper: wrapperFor() })
  await waitFor(() => expect(result.current.isError).toBe(true))
  expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/sites/s_a%2Ffiles%2Fraw%3Fpath%3D%2Fx.json')
  expect(result.current.error).toMatchObject({ code: 'site.not_found' })
})

it('returns the site when the requested id matches', async () => {
  const site = { id: 's_1', name: 'Alpha' }
  const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ site }), {
    headers: { 'Content-Type': 'application/json' },
  }))
  vi.stubGlobal('fetch', fetchMock)
  const { result } = renderHook(() => useSite('s_1'), { wrapper: wrapperFor() })
  await waitFor(() => expect(result.current.data).toEqual(site))
  expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/sites/s_1')
})
