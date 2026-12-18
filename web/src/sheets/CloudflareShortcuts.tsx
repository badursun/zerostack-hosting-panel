import { useState } from 'react'
import { Check, ChevronRight, Minus, RefreshCw, Wrench, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { StackableSheet } from '@/components/sheets'
import { useCloudflareAccounts, useCloudflareSite, useSystem } from '@/api/hooks'
import type { CloudflareDomainStatus, CloudflareSiteStatus, Domain, Site } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText, codeText, sslModeText } from '@/lib/cloudflare'
import { formatDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { BrandIcon } from '@/ui/brand-icon'
import { domainDetail } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { CloudflareDnsFix } from './CloudflareDnsFix'
import { CloudflareSitePanel } from './CloudflarePanel'
import { useCloudflarePurge } from './useCloudflarePurge'

type Light = { id: string; kind: 'ok' | 'bad' | 'off'; label: string; detail: string }

const look = {
  ok: { Icon: Check, box: 'bg-[var(--status-ok)] text-white', text: '' },
  bad: { Icon: X, box: 'bg-[var(--status-bad)] text-white', text: 'text-[var(--status-bad-fg)]' },
  off: { Icon: Minus, box: 'bg-muted-foreground/25 text-foreground', text: 'text-muted-foreground' },
} as const

/** A small sign: its shape and colour say how it is, the rest is in the tooltip and one click away. */
function Indicator({ light, onClick }: { light: Light; onClick: () => void }) {
  const { Icon, box, text } = look[light.kind]
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          data-kind={light.kind}
          aria-label={`${light.label}: ${light.detail}`}
          onClick={onClick}
          className={cn('focus-visible:ring-ring/50 pointer-coarse:min-h-9 inline-flex items-center gap-1 text-xs font-medium outline-none focus-visible:ring-2', text)}
        >
          <span aria-hidden="true" className={cn('flex size-3.5 items-center justify-center', box)}>
            <Icon className="size-2.5" strokeWidth={3.5} />
          </span>
          {light.label}
        </button>
      </TooltipTrigger>
      <TooltipContent className="max-w-72">{light.detail}</TooltipContent>
    </Tooltip>
  )
}

/**
 * One compact row about Cloudflare in the site summary: how DNS, proxy, SSL and cache are doing,
 * and the two things one does there. With an account connected its place is held from the start,
 * so that nothing below it moves when the answer comes.
 */
export function CloudflareShortcuts({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const system = useSystem()
  const accounts = useCloudflareAccounts()
  const query = useCloudflareSite(site.id)
  const purge = useCloudflarePurge(site.id)
  const [allOpen, setAllOpen] = useState(false)
  const [fix, setFix] = useState({ open: false, session: 0 })

  const primary = site.domains.find((d) => d.primary) ?? site.domains[0]
  const status = query.data
  if (!primary || (status ? !status.configured : !accounts.data?.length)) return null

  const zone = status?.domains.find((d) => d.zone_found && d.domain.toLowerCase() === primary.name.toLowerCase())
  const openAll = () => setAllOpen(true)
  const dns = dnsKind(primary)

  function fixDns() {
    if (system.data && (system.data.public_ips ?? []).length === 0) toast(t('cloudflare.shortcut.noPublicIps'), 'error')
    else setFix((current) => ({ open: true, session: current.session + 1 }))
  }

  function lights(last: CloudflareSiteStatus['last_purge'], found: CloudflareDomainStatus): Light[] {
    const purged = last && t('cloudflare.lastPurge', { time: formatDateTime(lang, last.at) })
    return [
      { id: 'dns', kind: dns, label: 'DNS', detail: domainDetail(t, { ...primary!, proxy_state: 'ok', tls_state: 'unknown' }) || t(dns === 'ok' ? 'cloudflare.shortcut.dnsOk' : 'cloudflare.shortcut.dnsUnknown') },
      {
        id: 'proxy',
        kind: found.proxied ? 'ok' : 'off',
        label: 'Proxy',
        detail: t(found.proxied === true ? 'cloudflare.proxied' : found.proxied === false ? 'cloudflare.dnsOnly' : 'cloudflare.proxyUnknown'),
      },
      {
        id: 'ssl',
        kind: found.ssl_mode === 'strict' || found.ssl_mode === 'full' ? 'ok' : found.ssl_mode === 'flexible' || found.ssl_mode === 'off' ? 'bad' : 'off',
        label: 'SSL',
        detail: t('cloudflare.sslMode', { mode: sslModeText(t, found.ssl_mode) }),
      },
      {
        id: 'cache',
        kind: !last ? 'off' : last.status === 'accepted' ? 'ok' : 'bad',
        label: t('cloudflare.shortcut.cache'),
        detail: !last ? t('cloudflare.shortcut.neverPurged') : last.error ? `${purged} · ${codeText(t, last.error)}` : purged!,
      },
    ]
  }

  return (
    <section aria-label={t('settings.nav.cloudflare')} aria-busy={query.isPending} className="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl border p-3">
      <div className="flex min-w-0 flex-1 basis-64 items-center gap-3">
        <BrandIcon name="cloudflare" className="size-10" />
        <div className="grid min-w-0 gap-1">
          <h3 className="text-sm leading-5 font-medium">{t('settings.nav.cloudflare')}</h3>
          <div className="pointer-coarse:min-h-9 flex min-h-5 flex-wrap items-center gap-x-3 gap-y-1">
            {query.isPending ? (
              <>
                <span role="status" className="sr-only">
                  {t('cloudflare.shortcut.loading')}
                </span>
                <Skeleton className="h-3.5 w-48" />
              </>
            ) : status && zone ? (
              lights(status.last_purge, zone).map((light) => <Indicator key={light.id} light={light} onClick={openAll} />)
            ) : (
              <p className="text-muted-foreground text-xs break-words">{status ? t('cloudflare.shortcut.notFound') : cloudflareErrorText(t, query.error)}</p>
            )}
          </div>
        </div>
      </div>
      <div className="pointer-coarse:min-h-11 flex min-h-8 items-center gap-2">
        {query.isPending && <Skeleton className="h-8 w-40" />}
        {query.isError && !status && (
          <Button type="button" variant="outline" size="sm" onClick={() => void query.refetch()}>
            {t('common.retry')}
          </Button>
        )}
        {zone && (
          <>
            <Button type="button" variant={dns === 'bad' ? 'default' : 'outline'} size="sm" disabled={system.isPending} onClick={fixDns}>
              <Wrench aria-hidden="true" />
              {t('cloudflare.shortcut.dnsFix')}
            </Button>
            <Button type="button" variant="outline" size="sm" disabled={purge.isPending} onClick={() => purge.mutate()}>
              <RefreshCw aria-hidden="true" className={purge.isPending ? 'animate-spin motion-reduce:animate-none' : ''} />
              {t('cloudflare.shortcut.purge')}
            </Button>
          </>
        )}
        {status && (
          <Button type="button" variant="ghost" size="icon" className="pointer-fine:size-8" aria-label={t('cloudflare.shortcut.all')} onClick={openAll}>
            <ChevronRight aria-hidden="true" />
          </Button>
        )}
      </div>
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
        {allOpen && status && <CloudflareSitePanel siteId={site.id} status={status} />}
      </StackableSheet>
    </section>
  )
}

function dnsKind(d: Domain): Light['kind'] {
  if (d.dns_state === 'ok' || d.dns_state === 'proxied') return 'ok'
  return d.dns_state === 'mismatch' || d.dns_state === 'nxdomain' ? 'bad' : 'off'
}
