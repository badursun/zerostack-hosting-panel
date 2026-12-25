import { useEffect, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Copy, RefreshCw, RotateCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { siteApi, useCloudflareSite, useSite, useSystem } from '@/api/hooks'
import type { CloudflareSiteStatus, Domain, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatElapsed } from '@/lib/cloudflare-protection'
import { addressPairs, dnsKind, sslKind } from '@/lib/domain-state'
import { formatTimestampDate } from '@/lib/format'
import { BeforeAfter, RecordValue } from '@/ui/before-after'
import { BrandIcon } from '@/ui/brand-icon'
import { ErrorAlert } from '@/ui/form'
import { Indicator } from '@/ui/indicator'
import { Notice } from '@/ui/notice'
import { domainEdgeDetail, domainOriginNote } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { CloudflareDnsFix } from './CloudflareDnsFix'
import { showSite } from './common'

/** How long to wait before looking at DNS again after the lookup itself failed. */
export const dnsRetryDelayMs = 3000

/** After a site was created: whether each of its addresses (the main one first, then e.g. the www
 * that forwards to it) reaches this server, what is missing for that, and its certificate. The check starts by itself, and keeps trying by itself while the DNS lookup
 * cannot be answered at all (a temporary resolver failure, not a domain without records). */
export function DomainSetup({ site: created, dnsUpdated = false }: { site: Site; dnsUpdated?: boolean }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const system = useSystem()
  const cloudflare = useCloudflareSite(created.id)
  const site = useSite(created.id).data ?? created
  // Every address needs its own record: a www that forwards stays dead without one.
  const domains = site.domains.toSorted((a, b) => Number(b.primary) - Number(a.primary))
  const hideUpdated = site.domains.some((d) => {
    const kind = dnsKind(d)
    return kind === 'bad' || kind === 'warn' || d.dns_state === 'error' || d.tls_edge_state === 'error' || d.tls_state === 'error'
  })
  const show = (r: { site: Site }) => showSite(qc, r.site)
  const check = useMutation({ mutationFn: () => siteApi.checkDomains(created.id), onSuccess: show })
  const retry = useMutation({ mutationFn: (name: string) => siteApi.retryCertificate(created.id, name), onSuccess: show })
  const start = check.mutate
  useEffect(() => start(), [start])
  const failedCheck = check.data?.site.domains.some((d) => d.dns_state === 'error') ? check.data : undefined
  useEffect(() => {
    if (!failedCheck) return
    const timer = window.setTimeout(() => start(), dnsRetryDelayMs)
    return () => window.clearTimeout(timer)
  }, [failedCheck, start])
  if (!domains.length || !system.data) return null
  const managed = system.data.proxy !== 'none'
  const ips = system.data.public_ips
  const failed = check.error ?? retry.error
  return (
    <section aria-label={t('new.step.dns')} className="grid grid-cols-[minmax(0,1fr)] gap-3 border p-4">
      {dnsUpdated && !hideUpdated && (
        <p role="status" className="text-sm font-medium text-[var(--status-ok-fg)]">
          {t('new.dnsUpdated')}
        </p>
      )}
      {domains.map((domain) => (
        <div key={domain.name} className="grid grid-cols-[minmax(0,1fr)] gap-3">
          <span className="min-w-0 text-sm font-medium break-all">{domain.display}</span>
          <DomainState
            siteId={site.id}
            domain={domain}
            ips={ips}
            managed={managed}
            cloudflare={cloudflare.data}
            busy={retry.isPending && retry.variables === domain.name}
            onRetry={() => retry.mutate(domain.name)}
          />
        </div>
      ))}
      {!managed && <p className="text-muted-foreground text-xs">{t('domains.noProxy')}</p>}
      <ErrorAlert message={failed ? errorMessage(t, failed) : ''} />
      <Button type="button" variant="outline" size="sm" className="w-fit" disabled={check.isPending} aria-busy={check.isPending || undefined} onClick={() => check.mutate()}>
        <RefreshCw aria-hidden="true" className={check.isPending ? 'animate-spin motion-reduce:animate-none' : ''} />
        {check.isPending ? t('domains.checking') : t('domains.checkNow')}
      </Button>
    </section>
  )
}

/** How an address is doing, in signs: DNS, SSL, and the web server only when it has a problem. What
 * is wrong with DNS stands below, as what is there now beside what it must be. */
export function DomainState({
  siteId,
  domain: d,
  ips,
  managed,
  cloudflare,
  busy,
  onRetry,
}: {
  siteId: string
  domain: Domain
  ips: string[]
  managed: boolean
  cloudflare?: CloudflareSiteStatus
  busy: boolean
  onRetry: () => void
}) {
  const { t, lang } = useI18n()
  const [now] = useState(() => Date.now())
  const dns = dnsKind(d)
  const propagating = d.dns_state === 'propagating' || d.dns_state === 'propagating_stale'
  const propagatingStale = d.dns_state === 'propagating_stale'
  const cfDomain = cloudflare?.domains?.find((row) => row.domain.toLowerCase() === d.name.toLowerCase())
  const since = cfDomain?.record_updated_at ?? d.dns_propagating_since ?? d.checked_at
  const proxied = d.dns_state === 'proxied'
  const edgeReady = proxied && d.tls_edge_state === 'ready'
  const edgeError = proxied && d.tls_edge_state === 'error'
  const edgeDetail = edgeError ? domainEdgeDetail(t, d) : ''
  const originNote = domainOriginNote(t, d)
  const dnsText =
    d.dns_state === 'mismatch'
      ? t('domain.detail.mismatch', { ips: d.dns_detail ?? '' })
      : d.dns_state === 'nxdomain'
        ? t('domain.detail.nxdomain')
        : propagatingStale
          ? t('domain.detail.propagatingStale')
          : propagating
            ? since
              ? t('domain.detail.propagatingSince', { duration: formatElapsed(t, since, now) })
              : t('domain.detail.propagating')
          : proxied
            ? t(edgeReady ? 'domain.detail.cloudflareReady' : 'domain.detail.proxied')
            : d.dns_state === 'error'
              ? t('domain.detail.lookupError')
              : t(dns === 'ok' ? 'cloudflare.shortcut.dnsOk' : 'cloudflare.shortcut.dnsUnknown')
  const until = d.tls_state === 'ready' && d.tls_expires_at ? formatTimestampDate(lang, d.tls_expires_at) : ''
  const problem = d.tls_state === 'pending' || d.tls_state === 'error'
  const sslText = edgeError
    ? `${t('ssl.error')}. ${edgeDetail}`
    : until
      ? `${t('ssl.valid')}. ${t('ssl.validUntil', { date: until, issuer: d.tls_issuer || '–' })}`
      : d.tls_state === 'ready'
        ? t('ssl.valid')
        : problem
          ? `${t(d.tls_state === 'error' ? 'ssl.error' : 'ssl.pending')}. ${t('ssl.problemHint')}`
          : t(dns === 'bad' ? 'ssl.afterDns' : 'ssl.unknownHint')
  const routing = d.proxy_state === 'error' ? t('domain.detail.proxyError', { error: d.last_error ?? '' }) : d.tls_state === 'ready' && d.last_error ? t('domain.detail.notRouted') : ''
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
      <div className="flex min-h-6 flex-wrap items-center gap-x-4 gap-y-1">
        <Indicator kind={dns} label={'DNS'} detail={dnsText} />
        <Indicator kind={sslKind(d)} label={'SSL'} detail={sslText} />
        {until && <span className="text-muted-foreground -ms-2 text-xs">{until}</span>}
        {routing && <Indicator kind="bad" label={t('domains.webServer')} detail={routing} />}
        {problem && managed && !proxied && (
          <Button size="sm" variant="outline" disabled={busy} onClick={onRetry}>
            <RotateCw aria-hidden="true" className={busy ? 'animate-spin motion-reduce:animate-none' : ''} />
            {busy ? t('ssl.requesting') : t('ssl.request')}
          </Button>
        )}
      </div>
      {edgeReady && <Notice kind="ok">{t('domain.detail.cloudflareReady')}</Notice>}
      {edgeError && <Notice kind="bad">{edgeDetail}</Notice>}
      {originNote && <Notice kind="info">{originNote}</Notice>}
      {routing && <p className="text-destructive text-xs break-words">{routing}</p>}
      {propagating && <p role="status" className="text-xs break-words text-[var(--status-warn-fg)]">{dnsText}</p>}
      {dns === 'bad' && <DnsRecords siteId={siteId} domain={d} ips={ips} cloudflare={cloudflare} />}
    </div>
  )
}

/** The DNS record a domain needs beside the one it has, to enter by hand or to correct at
 * Cloudflare. */
export function DnsRecords({
  siteId,
  domain,
  ips,
  cloudflare,
}: {
  siteId: string
  domain: Domain
  ips: string[]
  cloudflare?: CloudflareSiteStatus
}) {
  const { t } = useI18n()
  const toast = useToast()
  const [fix, setFix] = useState({ open: false, session: 0 })
  const linked =
    !!cloudflare?.configured && cloudflare.domains.some((d) => d.zone_found && d.domain.toLowerCase() === domain.name.toLowerCase())
  // Without the server's own address there is nothing to point the domain to.
  if (ips.length === 0) return <Notice kind="bad">{t('domains.dnsNoIp')}</Notice>
  const type = (ip: string) => (ip.includes(':') ? 'AAAA' : 'A')
  return (
    <div className="grid gap-2">
      <BeforeAfter
        label={t('domains.dnsTable', { domain: domain.display })}
        before={t('change.now')}
        after={t('change.needed')}
        rows={addressPairs(domain.dns_detail ?? '', ips).map(({ key, from, to, same }) => ({
          key,
          same,
          from: from && <RecordValue type={type(from)} content={from} />,
          to: to && (
            <span className="flex items-center gap-1">
              <span className="min-w-0 flex-1">
                <RecordValue type={type(to)} content={to} />
              </span>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="pointer-fine:size-6 -my-1 shrink-0"
                aria-label={`${t('common.copy')}: ${to}`}
                onClick={() => void navigator.clipboard?.writeText(to).then(() => toast(t('common.copied')))}
              >
                <Copy aria-hidden="true" className="size-3.5" />
              </Button>
            </span>
          ),
        }))}
      />
      {linked ? (
        <>
          <Button type="button" size="sm" className="w-fit max-sm:w-full" onClick={() => setFix((current) => ({ open: true, session: current.session + 1 }))}>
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
      ) : (
        <p className="text-muted-foreground text-xs">{t('domains.dnsHow')}</p>
      )}
    </div>
  )
}
