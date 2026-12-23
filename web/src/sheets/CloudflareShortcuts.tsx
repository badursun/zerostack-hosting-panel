import { useState } from 'react'
import { ChevronRight, MoreHorizontal, RefreshCw, ShieldAlert, Wrench } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { useCloudflareAccounts, useCloudflareProtection, useCloudflareSite, useSystem } from '@/api/hooks'
import type { CloudflareDomainStatus, CloudflareSiteStatus, Site } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText, codeText, sslModeText } from '@/lib/cloudflare'
import { formatElapsed } from '@/lib/cloudflare-protection'
import { formatDateTime } from '@/lib/format'
import { BrandIcon } from '@/ui/brand-icon'
import { dnsKind } from '@/lib/domain-state'
import { Indicator, type IndicatorKind } from '@/ui/indicator'
import { Status, domainDetail } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { CloudflareDnsFix } from './CloudflareDnsFix'
import { CloudflareSitePanel } from './CloudflarePanel'
import { useCloudflarePurge } from './useCloudflarePurge'

type Light = { id: string; kind: IndicatorKind; label: string; detail: string }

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
  const [now] = useState(() => Date.now())
  const primary = site.domains.find((d) => d.primary) ?? site.domains[0]
  const status = query.data
  const zone = status?.domains.find((d) => d.zone_found && d.domain.toLowerCase() === primary?.name.toLowerCase())
  const protection = useCloudflareProtection(site.id, !!zone)
  const purge = useCloudflarePurge(site.id)
  const [allOpen, setAllOpen] = useState(false)
  const [fix, setFix] = useState({ open: false, session: 0 })

  if (!primary || (status ? !status.configured : !accounts.data?.length)) return null

  const attack = protection.data?.attack
  const attackOn = !!attack?.available && attack.enabled
  const attackDuration = attack && attack.enabled_at > 0 ? formatElapsed(t, attack.enabled_at, now) : ''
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
    <section aria-label={t('settings.nav.cloudflare')} aria-busy={query.isPending} className="flex flex-wrap items-center gap-x-4 gap-y-2 border-y py-2.5">
      <div className="flex min-w-0 flex-1 basis-64 items-center gap-3">
        <BrandIcon name="cloudflare" className="self-start mt-0.5" />
        <div className="grid min-w-0 gap-1">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <h3 className="text-sm leading-5 font-medium">{t('settings.nav.cloudflare')}</h3>
            {attackOn && attack && (
              <Status kind={attack.partial || !attack.effective ? 'warn' : 'bad'} className="gap-1">
                <ShieldAlert aria-hidden="true" className="size-3.5" />
                {attackDuration
                  ? t(attack.partial ? 'cloudflare.attack.shortcutPartial' : 'cloudflare.attack.shortcut', { duration: attackDuration })
                  : t(attack.partial ? 'cloudflare.attack.state.partial' : 'cloudflare.attack.shortcutUnknown')}
              </Status>
            )}
          </div>
          <div className="pointer-coarse:min-h-9 flex min-h-5 flex-wrap items-center gap-x-3 gap-y-1">
            {query.isPending ? (
              <>
                <span role="status" className="sr-only">
                  {t('cloudflare.shortcut.loading')}
                </span>
                <Skeleton className="h-3.5 w-48" />
              </>
            ) : status && zone ? (
              lights(status.last_purge, zone).map((light) => <Indicator key={light.id} kind={light.kind} label={light.label} detail={light.detail} onClick={openAll} />)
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
            {/* Fixing DNS comes forward only while DNS is not right; otherwise it waits in the menu. */}
            {dns !== 'ok' && (
              <Button type="button" variant={dns === 'bad' ? 'default' : 'outline'} size="sm" disabled={system.isPending} onClick={fixDns}>
                <Wrench aria-hidden="true" />
                {t('cloudflare.shortcut.dnsFix')}
              </Button>
            )}
            <Button type="button" variant="outline" size="sm" disabled={purge.isPending} aria-busy={purge.isPending || undefined} onClick={() => purge.mutate()}>
              <RefreshCw aria-hidden="true" className={purge.isPending ? 'animate-spin motion-reduce:animate-none' : ''} />
              {purge.isPending ? t('cloudflare.shortcut.purging') : t('cloudflare.shortcut.purge')}
            </Button>
          </>
        )}
        {/* One menu for the rest: Fix DNS while DNS is right, and the details. */}
        {status && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button type="button" variant="ghost" size="icon" className="pointer-fine:size-8" aria-label={t('cloudflare.shortcut.more')}>
                <MoreHorizontal aria-hidden="true" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {zone && dns === 'ok' && (
                <DropdownMenuItem disabled={system.isPending} onSelect={fixDns}>
                  <Wrench />
                  {t('cloudflare.shortcut.dnsFix')}
                </DropdownMenuItem>
              )}
              <DropdownMenuItem onSelect={openAll}>
                <ChevronRight />
                {t('cloudflare.shortcut.all')}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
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
