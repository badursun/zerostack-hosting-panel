import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { RefreshCw, Wrench } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { cloudflareApi, keys, useCloudflareSite, useSystem } from '@/api/hooks'
import type { CloudflarePurgeResult, Site } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { accountProblemText, cloudflareErrorText, codeText, sslModeText } from '@/lib/cloudflare'
import { formatDateTime } from '@/lib/format'
import { BrandIcon } from '@/ui/brand-icon'
import { ErrorAlert } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Status } from '@/ui/status'
import { CloudflareDnsFix } from './CloudflareDnsFix'
import { CloudflareSitePanel } from './CloudflarePanel'

/**
 * Small Cloudflare block in the site summary: one-click cache clear with an inline result, the
 * DNS fix when the domain is not pointing here, the proxy/SSL/last-purge status and a way to
 * open the full Cloudflare sheet. Only shown when the site's main domain is in a connected
 * account.
 */
export function CloudflareShortcuts({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const system = useSystem()
  const statusQuery = useCloudflareSite(site.id)
  const [allOpen, setAllOpen] = useState(false)
  const [fix, setFix] = useState({ open: false, session: 0 })
  const [result, setResult] = useState<CloudflarePurgeResult | null>(null)
  const purge = useMutation({
    mutationFn: () => cloudflareApi.purge(site.id),
    onSuccess: (data) => setResult(data),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.cloudflareSite(site.id) }),
  })

  const primary = site.domains.find((d) => d.primary) ?? site.domains[0]
  const status = statusQuery.data
  if (!primary || !status?.configured) return null
  const zone = status.domains.find((d) => d.zone_found && d.domain.toLowerCase() === primary.name.toLowerCase())
  if (!zone) return null

  const dnsPointsHere = primary.dns_state === 'ok' || primary.dns_state === 'proxied'
  const publicIps = system.data?.public_ips ?? []
  const canFixDns = publicIps.length > 0
  const noPublicIps = !system.isPending && publicIps.length === 0
  const proxyText =
    zone.proxied === true ? t('cloudflare.proxied') : zone.proxied === false ? t('cloudflare.dnsOnly') : t('cloudflare.proxyUnknown')
  const last = status.last_purge

  return (
    <section aria-label={t('settings.nav.cloudflare')} className="grid gap-3 rounded-xl border p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 text-sm font-medium">
          <BrandIcon name="cloudflare" className="size-5" />
          {t('settings.nav.cloudflare')}
        </h3>
        <Button type="button" variant="ghost" size="sm" onClick={() => setAllOpen(true)}>
          {t('cloudflare.shortcut.all')}
        </Button>
      </div>
      <div className="text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
        <span>{proxyText}</span>
        <span>{t('cloudflare.sslMode', { mode: sslModeText(t, zone.ssl_mode) })}</span>
        {last ? (
          <span className="flex flex-wrap items-center gap-1.5">
            {t('cloudflare.lastPurge', { time: formatDateTime(lang, last.at) })}
            <Status kind={last.status === 'accepted' ? 'ok' : 'bad'}>
              {last.status === 'accepted' ? t('cloudflare.purgeStatus.accepted') : t('cloudflare.purgeStatus.failed')}
            </Status>
            {last.error && <span className="text-destructive break-words">{codeText(t, last.error)}</span>}
          </span>
        ) : (
          <span>{t('cloudflare.shortcut.neverPurged')}</span>
        )}
      </div>
      {!dnsPointsHere && (
        <p className="text-xs font-medium break-words text-[var(--status-warn-fg)]">{t('cloudflare.shortcut.dnsNeedsFix')}</p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          variant={dnsPointsHere ? 'outline' : 'default'}
          size="sm"
          className="max-sm:w-full"
          disabled={!canFixDns}
          onClick={() => setFix((current) => ({ open: true, session: current.session + 1 }))}
        >
          <Wrench aria-hidden="true" />
          {t('cloudflare.shortcut.dnsFix')}
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="max-sm:w-full"
          disabled={purge.isPending}
          onClick={() => {
            setResult(null)
            purge.mutate()
          }}
        >
          <RefreshCw aria-hidden="true" className={purge.isPending ? 'animate-spin motion-reduce:animate-none' : ''} />
          {purge.isPending ? t('cloudflare.purging') : t('cloudflare.shortcut.purge')}
        </Button>
      </div>
      {noPublicIps && (
        <Notice kind="bad">{t('cloudflare.shortcut.noPublicIps')}</Notice>
      )}
      {/* Reserved: "Under attack mode" and "Bot protection" once their APIs are verified. */}
      {purge.isError && <ErrorAlert message={cloudflareErrorText(t, purge.error)} />}
      {result && (
        <div role="status" className="grid gap-1 text-xs">
          {result.error && (
            <span className="text-destructive font-medium break-words">
              {t('cloudflare.purgeFailed', { error: codeText(t, result.error) })}
            </span>
          )}
          {result.zones.map((item) => (
            <span
              key={item.zone_id}
              className={
                item.accepted
                  ? 'font-medium break-words text-[var(--status-ok-fg)]'
                  : 'text-destructive font-medium break-words'
              }
            >
              {item.accepted
                ? t('cloudflare.purgedZone', { zone: item.zone_name, hosts: item.hosts.join(', ') })
                : t('cloudflare.purgeZoneFailed', { zone: item.zone_name, error: codeText(t, item.error ?? 'internal') })}
            </span>
          ))}
          {result.account_problems.map((problem) => (
            <span key={`${problem.account_id}:${problem.error}`} className="text-destructive font-medium break-words">
              {accountProblemText(t, problem)}
            </span>
          ))}
          {result.unmatched.length > 0 && (
            <span className="text-muted-foreground break-words">{t('cloudflare.unmatched', { hosts: result.unmatched.join(', ') })}</span>
          )}
        </div>
      )}
      <CloudflareDnsFix
        key={fix.session}
        open={fix.open}
        session={fix.session}
        siteId={site.id}
        domain={primary.name}
        display={primary.display}
        onClose={() => setFix((current) => ({ ...current, open: false }))}
      />
      <StackableSheet open={allOpen} onOpenChange={setAllOpen} title={t('settings.nav.cloudflare')} size="md">
        {allOpen && <CloudflareSitePanel siteId={site.id} status={status} />}
      </StackableSheet>
    </section>
  )
}
