import type { Domain, Site } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { cn } from '@/lib/utils'

// Status colours come from CSS variables so the colour-blind-safe palette can replace them.
const tone = {
  ok: 'bg-[color-mix(in_oklab,var(--status-ok)_13%,transparent)] text-[var(--status-ok-fg)] [--dot:var(--status-ok)]',
  warn: 'bg-[color-mix(in_oklab,var(--status-warn)_16%,transparent)] text-[var(--status-warn-fg)] [--dot:var(--status-warn)]',
  bad: 'bg-[color-mix(in_oklab,var(--status-bad)_13%,transparent)] text-[var(--status-bad-fg)] [--dot:var(--status-bad)]',
  info: 'bg-primary/10 text-primary [--dot:var(--primary)]',
  muted: 'bg-muted text-muted-foreground [--dot:var(--muted-foreground)]',
} as const

/** A soft status badge with a coloured dot. */
export function Status({ kind, children, className }: { kind: keyof typeof tone; children: React.ReactNode; className?: string }) {
  return (
    <span className={cn('inline-flex h-6 items-center gap-1.5 rounded-md px-2 text-xs font-medium whitespace-nowrap', tone[kind], className)}>
      <span aria-hidden="true" className="size-1.5 shrink-0 bg-[var(--dot)]" />
      {children}
    </span>
  )
}

/** Status as quiet text: a small dot and a word, coloured only for a warning or a problem
 * (ADR-0026). Good news stays in the text colour. */
export function StatusText({ kind, children }: { kind: keyof typeof tone; children: React.ReactNode }) {
  const dot = { ok: 'bg-[var(--status-ok)]', warn: 'bg-[var(--status-warn)]', bad: 'bg-[var(--status-bad)]', info: 'bg-primary', muted: 'bg-muted-foreground' }[kind]
  const text = kind === 'warn' ? 'font-medium text-[var(--status-warn-fg)]' : kind === 'bad' ? 'font-medium text-[var(--status-bad-fg)]' : 'text-muted-foreground'
  return (
    <span className={cn('inline-flex items-center gap-1.5 text-[13px] whitespace-nowrap', text)}>
      <span aria-hidden="true" className={cn('size-1.5 shrink-0', dot)} />
      {children}
    </span>
  )
}

export function StateBadge({ state }: { state: Site['state'] }) {
  const { t } = useI18n()
  if (state === 'active') return <Status kind="ok">{t('site.state.active')}</Status>
  if (state === 'maintenance') return <Status kind="muted">{t('site.state.maintenance')}</Status>
  return <Status kind="muted">{t('site.state.suspended')}</Status>
}

export function RenewalBadge({ site }: { site: Site }) {
  const { t } = useI18n()
  if (site.renewal === 'expired') return <Status kind="bad">{t('site.renewal.expired', { count: -site.days_left })}</Status>
  if (site.renewal === 'due_soon') return <Status kind="warn">{t('site.renewal.dueSoon', { count: site.days_left })}</Status>
  return <Status kind="muted">{t('site.renewal.ok')}</Status>
}

/** One summary of what the panel observed for a domain. Priority: edge error, DNS
 * wrong/missing, propagating, then ready through Cloudflare. */
export function domainStatus(d: Domain): { kind: keyof typeof tone; key: MessageKey } {
  if (d.proxy_state === 'error') return { kind: 'bad', key: 'domain.status.proxyError' }
  if (d.proxy_state === 'pending') return { kind: 'muted', key: 'domain.status.pending' }
  if (d.dns_state === 'proxied' && d.tls_edge_state === 'error') return { kind: 'bad', key: 'domain.status.cloudflareError' }
  if (d.dns_state === 'mismatch' || d.dns_state === 'nxdomain') return { kind: 'bad', key: 'domain.status.waitingDNS' }
  if (d.dns_state === 'error') return { kind: 'muted', key: 'domain.status.lookupError' }
  if (d.dns_state === 'propagating') return { kind: 'warn', key: 'domain.status.propagating' }
  if (d.dns_state === 'propagating_stale') return { kind: 'warn', key: 'domain.status.propagatingStale' }
  if (d.tls_state === 'pending') return { kind: 'warn', key: 'domain.status.waitingTLS' }
  if (d.tls_state === 'error') return { kind: 'bad', key: 'domain.status.tlsError' }
  if (d.tls_state === 'ready') {
    if (d.last_error) return { kind: 'warn', key: 'domain.status.notRouted' }
    if (d.dns_state === 'proxied' && d.tls_edge_state === 'ready') return { kind: 'ok', key: 'domain.status.cloudflareReady' }
    return { kind: 'ok', key: 'domain.status.live' }
  }
  if (d.dns_state === 'ok' || d.dns_state === 'proxied') return { kind: 'ok', key: 'domain.status.connected' }
  if (d.checked_at) return { kind: 'muted', key: 'domain.status.unknown' }
  return { kind: 'muted', key: 'domain.status.unchecked' }
}

export function DomainBadge({ domain }: { domain: Domain }) {
  const { t } = useI18n()
  const s = domainStatus(domain)
  return <Status kind={s.kind}>{t(s.key)}</Status>
}

/** Why the Cloudflare edge certificate check failed, in the panel's language. */
export function domainEdgeDetail(t: ReturnType<typeof useI18n>['t'], d: Domain): string {
  if (d.dns_state !== 'proxied' || d.tls_edge_state !== 'error') return ''
  const keys: Record<string, MessageKey> = {
    handshake: 'domain.detail.cloudflareHandshake',
    hostname: 'domain.detail.cloudflareHostname',
    certificate: 'domain.detail.cloudflareCertificate',
    unreachable: 'domain.detail.cloudflareUnreachable',
  }
  let text = t(keys[d.tls_edge_error ?? ''] ?? 'domain.detail.cloudflareCertificate', { host: d.display || d.name })
  if (d.tls_edge_deep) text += ` ${t('domain.detail.cloudflareTwoLevel', { zone: d.tls_edge_zone || '…' })}`
  return text
}

/** The informational note for a proxied domain whose origin certificate is not ready for Full (strict). */
export function domainOriginNote(t: ReturnType<typeof useI18n>['t'], d: Domain): string {
  if (d.dns_state === 'proxied' && d.tls_edge_state === 'ready' && d.tls_origin_state && d.tls_origin_state !== 'ready') {
    return t('domain.detail.cloudflareOrigin')
  }
  return ''
}

/** The reason behind a domain's state, in the panel's language. Technical details from the
 * proxy are shown verbatim only for routing errors, where they help the operator. */
export function domainDetail(t: ReturnType<typeof useI18n>['t'], d: Domain): string {
  if (d.proxy_state === 'error') return t('domain.detail.proxyError', { error: d.last_error ?? '' })
  if (d.dns_state === 'proxied' && d.tls_edge_state === 'error') return domainEdgeDetail(t, d)
  if (d.dns_state === 'mismatch') return t('domain.detail.mismatch', { ips: d.dns_detail ?? '' })
  if (d.dns_state === 'nxdomain') return t('domain.detail.nxdomain')
  if (d.dns_state === 'error') return t('domain.detail.lookupError')
  if (d.dns_state === 'propagating') return t('domain.detail.propagating')
  if (d.dns_state === 'propagating_stale') return t('domain.detail.propagatingStale')
  if (d.tls_state === 'pending') return t('domain.detail.tlsPending')
  if (d.tls_state === 'error') return t('domain.detail.tlsError')
  if (d.tls_state === 'ready' && d.last_error) return t('domain.detail.notRouted')
  if (d.dns_state === 'proxied' && d.tls_edge_state === 'ready') return t('domain.detail.cloudflareReady')
  if (d.dns_state === 'proxied') return t('domain.detail.proxied')
  return ''
}

/** A site's initial in a tinted square, stable per site. */
export function SiteAvatar({ site, size = 'md' }: { site: Pick<Site, 'id' | 'name'>; size?: 'md' | 'lg' }) {
  const palette = ['bg-blue-500/12 text-blue-700 dark:text-blue-300', 'bg-violet-500/12 text-violet-700 dark:text-violet-300', 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300', 'bg-amber-500/15 text-amber-700 dark:text-amber-300', 'bg-rose-500/12 text-rose-700 dark:text-rose-300', 'bg-cyan-500/12 text-cyan-700 dark:text-cyan-300']
  let h = 0
  for (const c of site.id) h = (h * 31 + c.charCodeAt(0)) >>> 0
  return (
    <span
      aria-hidden="true"
      className={cn(
        'flex shrink-0 items-center justify-center rounded-lg font-semibold uppercase',
        palette[h % palette.length],
        size === 'lg' ? 'size-12 text-lg' : 'size-8 text-sm',
      )}
    >
      {site.name.trim().charAt(0) || '·'}
    </span>
  )
}
