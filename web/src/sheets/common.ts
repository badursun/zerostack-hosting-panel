import { useQueryClient } from '@tanstack/react-query'
import { useCallback } from 'react'
import { keys } from '@/api/hooks'

/** Refreshes a site and the site list after a change. */
export function useRefreshSite(id: string) {
  const qc = useQueryClient()
  return useCallback(async () => {
    await Promise.all([qc.invalidateQueries({ queryKey: keys.site(id) }), qc.invalidateQueries({ queryKey: keys.sites, exact: true }), qc.invalidateQueries({ queryKey: ['dashboard'] })])
  }, [qc, id])
}
