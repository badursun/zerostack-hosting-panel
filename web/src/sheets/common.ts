import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useCallback } from 'react'
import { keys } from '@/api/hooks'
import type { Site } from '@/api/types'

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

/** Shows a site returned by a change right away. A read that started before the change is
 * cancelled so its older answer cannot overwrite the newer one when it arrives. */
export async function showSite(qc: QueryClient, site: Site) {
  await qc.cancelQueries({ queryKey: keys.site(site.id) })
  qc.setQueryData(keys.site(site.id), site)
  void invalidateSites(qc)
}

/** Refreshes a site, the site list, the start page and site health after a change. */
export function useRefreshSite(id: string) {
  const qc = useQueryClient()
  return useCallback(async () => {
    await Promise.all([qc.invalidateQueries({ queryKey: keys.site(id) }), invalidateSites(qc)])
  }, [qc, id])
}
