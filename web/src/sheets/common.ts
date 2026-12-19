import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useCallback } from 'react'
import { keys } from '@/api/hooks'

/** Refreshes the site list, the start page and site health after a site was added, removed or changed. */
export async function invalidateSites(qc: QueryClient, everySite = false) {
  await Promise.all([
    qc.invalidateQueries({ queryKey: keys.sites, exact: !everySite }),
    qc.invalidateQueries({ queryKey: ['dashboard'] }),
    qc.invalidateQueries({ queryKey: keys.healthSites }),
  ])
}

/** Same for components that change the list of sites without a site sheet open. */
export function useSitesChanged() {
  const qc = useQueryClient()
  return useCallback(() => invalidateSites(qc), [qc])
}

/** Refreshes a site, the site list, the start page and site health after a change. */
export function useRefreshSite(id: string) {
  const qc = useQueryClient()
  return useCallback(async () => {
    await Promise.all([qc.invalidateQueries({ queryKey: keys.site(id) }), invalidateSites(qc)])
  }, [qc, id])
}
