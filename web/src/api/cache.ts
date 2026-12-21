import type { QueryClient, QueryKey } from '@tanstack/react-query'

/** Writes a newer server answer into the cache and cancels a read of the same key that is still
 * in flight, so its older answer cannot replace it when it arrives. */
export function putQueryData<T>(qc: QueryClient, queryKey: QueryKey, data: T | ((old: T | undefined) => T | undefined)): void {
  void qc.cancelQueries({ queryKey, exact: true })
  qc.setQueryData<T>(queryKey, data)
}
