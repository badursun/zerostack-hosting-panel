import { renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { expect, it } from 'vitest'
import { useAgentModels } from './api'

// The settings' model list caches the answer under the same key as it came; the agent sheet
// opened afterwards must still read a list (it crashed with "some is not a function").
it('reads the model list from what the settings cached under the same key', async () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  qc.setQueryData(['agent', 'models', 'p1'], { models: [{ id: 'm1', name: 'Model one', tools: true }], listed_at: 1 })
  const { result } = renderHook(() => useAgentModels('p1'), {
    wrapper: ({ children }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>,
  })
  await waitFor(() => expect(result.current.data).toEqual([{ id: 'm1', name: 'Model one', tools: true }]))
})
