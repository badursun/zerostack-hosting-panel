import { useCallback } from 'react'
import { useSearchParams } from 'react-router'

// Sheets are addressed by the URL, so Back closes the top sheet and links can be shared:
//   ?new=1                       new site
//   ?site=<id>                   site
//   ?site=<id>&panel=<name>      a sheet opened from the site
//   ?site=<id>&panel=files&dir=… current folder; &file=<path> editor or preview
const order = ['new', 'site', 'panel', 'dir', 'file'] as const
type Key = (typeof order)[number]

export function useSheetNav() {
  const [params, setParams] = useSearchParams()
  const open = useCallback(
    (values: Partial<Record<Key, string>>, replace = false) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          for (const [k, v] of Object.entries(values)) {
            if (v === undefined) continue
            if (v === '') next.delete(k)
            else next.set(k, v)
          }
          return next
        },
        { replace },
      )
    },
    [setParams],
  )
  // Closing a level removes it and everything deeper.
  const close = useCallback(
    (key: Key) => {
      setParams((prev) => {
        const next = new URLSearchParams(prev)
        for (const k of order.slice(order.indexOf(key))) {
          if (k === 'dir' && key === 'file') continue
          next.delete(k)
        }
        return next
      })
    },
    [setParams],
  )
  return { params, open, close }
}
