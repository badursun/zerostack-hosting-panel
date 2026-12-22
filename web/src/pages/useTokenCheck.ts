import { useCallback, useEffect, useRef, useState } from 'react'
import { cloudflareApi } from '@/api/hooks'
import type { CloudflarePermission, CloudflareTokenCheck } from '@/api/types'
import { TOKEN_PERMISSIONS } from '@/lib/cloudflare-token'

type Check = { running: boolean; start?: CloudflareTokenCheck; found: Record<string, CloudflarePermission>; error: unknown }

/** Checks what the token of an account may do, one permission after the other as the answers come.
 * Coming back to the window checks again, as long as something is missing. */
export function useTokenCheck(accountId: string) {
  const [check, setCheck] = useState<Check>({ running: true, found: {}, error: null })
  const latest = useRef(0) // answers of an earlier check are not for this one
  const run = useCallback(async () => {
    const id = ++latest.current
    const update = (change: (c: Check) => Check) => id === latest.current && setCheck(change)
    update(() => ({ running: true, found: {}, error: null }))
    try {
      const start = await cloudflareApi.check(accountId)
      update((c) => ({ ...c, start, found: { zone_read: start.zone_read } }))
      if (start.zone_id)
        await Promise.all(
          TOKEN_PERMISSIONS.filter((p) => p.name !== 'zone_read').map(async ({ name }) => {
            const result = await cloudflareApi.checkPermission(accountId, name, { zone_id: start.zone_id, zone: start.zone, account_id: start.account_id }).catch(() => ({ name, status: 'unknown' as const }))
            update((c) => ({ ...c, found: { ...c.found, [name]: result } }))
          }),
        )
    } catch (error) {
      update((c) => ({ ...c, error }))
    }
    update((c) => ({ ...c, running: false }))
  }, [accountId])

  useEffect(() => {
    const counter = latest
    void Promise.resolve().then(run)
    return () => {
      counter.current += 1
    }
  }, [run])

  const incomplete = !check.running && (check.error !== null || check.start?.zones === 0 || Object.values(check.found).some((p) => p.status === 'missing'))
  useEffect(() => {
    if (!incomplete) return
    const back = () => document.visibilityState === 'visible' && void run()
    document.addEventListener('visibilitychange', back)
    return () => document.removeEventListener('visibilitychange', back)
  }, [incomplete, run])
  return { ...check, run }
}
