import { useEffect, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Lock, LockOpen, RefreshCw, RotateCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { keys, siteApi, useCloudflareSite, useSite, useSystem } from '@/api/hooks'
import type { CloudflareSiteStatus, Domain, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatTimestampDate } from '@/lib/format'
import { BrandIcon } from '@/ui/brand-icon'
import { Copyable } from '@/ui/copyable'
import { ErrorAlert } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { DomainBadge, domainDetail } from '@/ui/status'
import { CloudflareDnsFix } from './CloudflareDnsFix'

/** After a site was created: whether its domain reaches this server, what is missing for that, and
 * its certificate. The check starts by itself. */
export function DomainSetup({ site: created }: { site: Site }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const system = useSystem()
  const cloudflare = useCloudflareSite(created.id)
  const site = useSite(created.id).data ?? created
  const domain = site.domains.find((d) => d.primary) ?? site.domains[0]
  const show = (r: { site: Site }) => {
    qc.setQueryData(keys.site(created.id), r.site)
    void qc.invalidateQueries({ queryKey: keys.sites, exact: true })
  }
  const check = useMutation({ mutationFn: () => siteApi.checkDomains(created.id), onSuccess: show })
  const retry = useMutation({ mutationFn: (name: string) => siteApi.retryCertificate(created.id, name), onSuccess: show })
  const start = check.mutate
  useEffect(() => start(), [start])
  if (!domain || !system.data) return null
  const managed = system.data.proxy !== 'none'
  const failed = check.error ?? retry.error
  return (
    <section aria-label={t('new.step.dns')} className="grid grid-cols-[minmax(0,1fr)] gap-3 border p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="min-w-0 text-sm font-medium break-all">{domain.display}</span>
        <DomainBadge domain={domain} />
      </div>
      {domainDetail(t, domain) && <p className="text-muted-foreground text-xs break-words">{domainDetail(t, domain)}</p>}
      {domain.dns_state === 'ok' || domain.dns_state === 'proxied' ? (
        <p className="text-sm">{t('new.dnsDone')}</p>
      ) : (
        <DnsRecords siteId={site.id} domain={domain} ips={system.data.public_ips} cloudflare={cloudflare.data} />
      )}
      <SslRow domain={domain} managed={managed} busy={retry.isPending} onRetry={() => retry.mutate(domain.name)} />
      {!managed && <p className="text-muted-foreground text-xs">{t('domains.noProxy')}</p>}
      <ErrorAlert message={failed ? errorMessage(t, failed) : ''} />
      <Button type="button" variant="outline" size="sm" className="w-fit" disabled={check.isPending} onClick={() => check.mutate()}>
        <RefreshCw aria-hidden="true" className={check.isPending ? 'animate-spin motion-reduce:animate-none' : ''} />
        {t('domains.checkNow')}
      </Button>
    </section>
  )
}

/** The certificate: valid until when, or what is wrong and what can be done about it. */
export function SslRow({ domain: d, managed, busy, onRetry }: { domain: Domain; managed: boolean; busy: boolean; onRetry: () => void }) {
  const { t, lang } = useI18n()
  const valid = d.tls_state === 'ready'
  const problem = d.tls_state === 'pending' || d.tls_state === 'error'
  return (
    <div className="bg-muted/50 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg px-3 py-2 text-sm">
      {valid ? (
        <Lock aria-hidden="true" className="size-4 text-[var(--status-ok-fg)]" />
      ) : (
        <LockOpen aria-hidden="true" className={problem ? 'size-4 text-[var(--status-warn-fg)]' : 'text-muted-foreground size-4'} />
      )}
      <span className="grid min-w-0 flex-1 basis-48">
        <span className="font-medium">
          {valid ? t('ssl.valid') : d.tls_state === 'pending' ? t('ssl.pending') : d.tls_state === 'error' ? t('ssl.error') : t('ssl.unknown')}
        </span>
        <span className="text-muted-foreground text-xs">
          {valid
            ? t('ssl.validUntil', { date: formatTimestampDate(lang, d.tls_expires_at ?? 0), issuer: d.tls_issuer || '–' })
            : problem
              ? t('ssl.problemHint')
              : d.dns_state === 'nxdomain' || d.dns_state === 'mismatch'
                ? t('ssl.afterDns')
                : t('ssl.unknownHint')}
        </span>
      </span>
      {problem && managed && (
        <Button size="sm" variant="outline" disabled={busy} onClick={onRetry}>
          <RotateCw aria-hidden="true" className={busy ? 'animate-spin' : ''} />
          {busy ? t('ssl.requesting') : t('ssl.request')}
        </Button>
      )}
    </div>
  )
}

/** The DNS record a domain needs, to enter by hand or to correct at Cloudflare. */
export function DnsRecords({
  siteId,
  domain,
  ips,
  cloudflare,
}: {
  siteId: string
  domain: Pick<Domain, 'name' | 'display'>
  ips: string[]
  cloudflare?: CloudflareSiteStatus
}) {
  const { t } = useI18n()
  const [fix, setFix] = useState({ open: false, session: 0 })
  const linked =
    !!cloudflare?.configured && cloudflare.domains.some((d) => d.zone_found && d.domain.toLowerCase() === domain.name.toLowerCase())
  const fixControls = linked ? (
    <>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="w-fit max-sm:w-full"
        onClick={() => setFix((current) => ({ open: true, session: current.session + 1 }))}
      >
        <BrandIcon name="cloudflare" />
        {t('cloudflare.dns.fix')}
      </Button>
      <CloudflareDnsFix
        key={fix.session}
        open={fix.open}
        session={fix.session}
        siteId={siteId}
        domain={domain.name}
        display={domain.display}
        onClose={() => setFix((current) => ({ ...current, open: false }))}
      />
    </>
  ) : null
  // Without the server's own address there is nothing to point the domain to.
  if (ips.length === 0) return <Notice kind="bad">{t('domains.dnsNoIp')}</Notice>
  return (
    <div className="grid gap-2">
      <p className="text-xs">{t('domains.dnsHow')}</p>
      {ips.map((ip) => (
        <Copyable key={ip} label={t('domains.dnsRecord', { type: ip.includes(':') ? 'AAAA' : 'A', name: domain.display })} value={ip} />
      ))}
      {fixControls}
    </div>
  )
}
