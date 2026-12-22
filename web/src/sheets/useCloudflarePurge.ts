import { useMutation, useQueryClient } from '@tanstack/react-query'
import { cloudflareApi, keys } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { accountProblemText, cloudflareErrorText, codeText } from '@/lib/cloudflare'
import { useToast } from '@/ui/toast'

/** Clears the site's cache at Cloudflare and says in a toast what came of it. */
export function useCloudflarePurge(siteId: string) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  return useMutation({
    mutationFn: () => cloudflareApi.purge(siteId),
    onSuccess: (result) => {
      const cleared = result.zones.filter((zone) => zone.accepted).flatMap((zone) => zone.hosts)
      const problems = [
        ...(result.error ? [t('cloudflare.purgeFailed', { error: codeText(t, result.error) })] : []),
        ...result.zones.filter((zone) => !zone.accepted).map((zone) => t('cloudflare.purgeZoneFailed', { zone: zone.zone_name, error: codeText(t, zone.error ?? 'internal') })),
        ...result.account_problems.map((problem) => accountProblemText(t, problem)),
      ]
      const unmatched = result.unmatched.length > 0 ? [t('cloudflare.unmatched', { hosts: result.unmatched.join(', ') })] : []
      if (problems.length > 0) toast([...problems, ...unmatched].join('\n'), 'error')
      if (cleared.length > 0) toast([t('cloudflare.purgedHosts', { hosts: cleared.join(', ') }), ...(problems.length > 0 ? [] : unmatched)].join('\n'))
      else if (problems.length === 0) toast(unmatched[0] ?? t('cloudflare.noZones'), 'error')
    },
    onError: (e) => toast(cloudflareErrorText(t, e), 'error'),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.cloudflareSite(siteId) }),
  })
}
