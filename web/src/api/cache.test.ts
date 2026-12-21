import { QueryClient } from '@tanstack/react-query'
import { expect, it } from 'vitest'
import { putQueryData } from './cache'

it('cancels an in-flight read of the same key so its older answer cannot overwrite the new one', async () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  let finish: (value: string) => void = () => undefined
  const read = qc.fetchQuery({ queryKey: ['site', 's_1'], queryFn: () => new Promise<string>((resolve) => (finish = resolve)) })
  await Promise.resolve()
  putQueryData(qc, ['site', 's_1'], 'new')
  finish('old')
  await read.catch(() => undefined)
  expect(qc.getQueryData(['site', 's_1'])).toBe('new')
  expect(qc.getQueryState(['site', 's_1'])?.fetchStatus).toBe('idle')
})

it('leaves a different, longer key alone', async () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  let finish: (value: string) => void = () => undefined
  const child = qc.fetchQuery({ queryKey: ['site', 's_1', 'source'], queryFn: () => new Promise<string>((resolve) => (finish = resolve)) })
  await Promise.resolve()
  putQueryData(qc, ['site', 's_1'], 'new')
  finish('source')
  await child
  expect(qc.getQueryData(['site', 's_1', 'source'])).toBe('source')
})
