import { useState } from 'react'
import type { InfiniteData, UseInfiniteQueryResult } from '@tanstack/react-query'

type Paged<P> = UseInfiniteQueryResult<InfiniteData<P>>

/** Shows a cursor query one page at a time, so a long log never makes a long page. `key`
 * names what is listed (the filters): when it changes, the first page is shown again. */
export function usePages<P>(query: Paged<P>, key: string) {
  const [at, setAt] = useState({ key, index: 0 })
  const pages = query.data?.pages ?? []
  const index = Math.max(0, Math.min(at.key === key ? at.index : 0, pages.length - 1))
  const busy = query.isFetchingNextPage || query.isPlaceholderData
  return {
    page: pages[index],
    index,
    busy,
    hasOlder: index + 1 < pages.length || query.hasNextPage,
    newer: () => setAt({ key, index: index - 1 }),
    older: async () => {
      if (index + 1 >= pages.length) {
        const r = await query.fetchNextPage()
        if (r.isError || (r.data?.pages.length ?? 0) <= index + 1) return
      }
      setAt({ key, index: index + 1 })
    },
  }
}

/** What the Pager needs to know. */
export type Pages = Omit<ReturnType<typeof usePages>, 'page'>
