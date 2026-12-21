import { QueryClient } from '@tanstack/react-query'
import { expect, it } from 'vitest'
import type { Site } from '@/api/types'
import { keys } from '@/api/hooks'
import { showSite } from './common'

const site = {
  id: 's_1', name: 'Alpha', state: 'active', opens_on: '2026-12-19', expires_on: '2027-12-19',
  renewal: 'ok', days_left: 365, generation: 1, domains: [], created_at: 1, updated_at: 1,
} as Site

it('cancels only the in-flight read of the site itself and leaves a child read alone', async () => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  let finishSite: (value: Site) => void = () => undefined
  let finishSource: (value: string) => void = () => undefined
  const siteRead = qc.fetchQuery({ queryKey: keys.site(site.id), queryFn: () => new Promise<Site>((r) => (finishSite = r)) })
  const sourceRead = qc.fetchQuery({ queryKey: [...keys.site(site.id), 'source'], queryFn: () => new Promise<string>((r) => (finishSource = r)) })
  await Promise.resolve()
  showSite(qc, site)
  finishSite({ ...site, name: 'old' })
  finishSource('source')
  await siteRead.catch(() => undefined)
  await sourceRead
  expect(qc.getQueryData<Site>(keys.site(site.id))?.name).toBe('Alpha')
  expect(qc.getQueryData([...keys.site(site.id), 'source'])).toBe('source')
})
