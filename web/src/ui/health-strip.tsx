import { Fragment } from 'react'
import { RefreshCw } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate, useSearchParams } from 'react-router'
import { Button } from '@/components/ui/button'
import { healthApi, keys, useSiteHealth } from '@/api/hooks'
import type { SiteHealth, SiteHealthStatus } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey, Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'
import { useToast } from '@/ui/toast'

// A small dot in the status colour (ADR-0026): a word beside it always says what it means.
const signs = {
  ok: 'bg-[var(--status-ok)]',
  red: 'bg-[var(--status-bad)]',
  yellow: 'bg-[var(--status-warn)]',
  grey: 'bg-muted-foreground/60',
} as const

type HealthFilter = 'fine' | 'attention' | 'paused' | 'unchecked' | 'neutral'
type HealthSegment = Exclude<HealthFilter, 'neutral'>

/** The small sign a site carries in the list: its colour says how it is, the text beside it why. */
export function HealthSign({ status, className }: { status: SiteHealthStatus; className?: string }) {
  return <span aria-hidden="true" className={cn('size-1.5 shrink-0', signs[status], className)} />
}

/** One short reason for a site's sign, translated from the API's code. */
export function healthReason(t: Translate, health: SiteHealth | undefined): string {
  if (!health) return ''
  if (health.status === 'ok') return t('health.reason.ok')
  const key = `health.reason.${health.reason ?? ''}` as MessageKey
  const text = t(key)
  return text === key ? t('health.reason.unknown') : text
}

// Good news and neutral states in the muted text colour; only warnings and problems are coloured.
const tone: Record<SiteHealthStatus, string> = {
  ok: 'text-muted-foreground',
  grey: 'text-muted-foreground',
  yellow: 'font-medium text-[var(--status-warn-fg)]',
  red: 'font-medium text-[var(--status-bad-fg)]',
}

export function HealthLine({ health }: { health?: SiteHealth }) {
  const { t } = useI18n()
  if (!health) return null
  return (
    <span className={cn('flex min-w-0 items-center gap-1.5 text-[13px]', tone[health.status])} title={healthReason(t, health)}>
      <HealthSign status={health.status} />
      <span className="truncate">{healthReason(t, health)}</span>
    </span>
  )
}

/** The narrow strip over the list of sites: only non-zero counts (fine, need attention, paused,
 * not checked yet), and a Check now button that queues the stored checks a few at a time. A click
 * leads to the site list filtered by that sign (`/sites?show=…`). Ready to be placed on any page
 * under the router. */
export function HealthStrip() {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const health = useSiteHealth()
  const check = useMutation({
    mutationFn: healthApi.check,
    onSuccess: async () => {
      toast(t('sites.health.checkQueued'))
      await qc.invalidateQueries({ queryKey: keys.healthSites })
    },
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  if (!health.data) return null
  const summary = health.data.summary
  const checking = health.data.checking || check.isPending
  const show = params.get('show')
  const active: HealthFilter | 'all' = show === 'fine' || show === 'attention' || show === 'paused' || show === 'unchecked' || show === 'neutral' ? show : 'all'
  const paused =
    summary.paused ??
    health.data.sites.filter((h) => h.status === 'grey' && (h.reason === 'suspended' || h.reason === 'maintenance')).length
  const unchecked = summary.unchecked ?? Math.max(0, summary.neutral - paused)
  const go = (next: HealthSegment) => navigate(active === next ? '/sites' : `/sites?show=${next}`)
  const segments: { key: HealthSegment; sign: SiteHealthStatus; label: string }[] = []
  if (summary.fine > 0) segments.push({ key: 'fine', sign: 'ok', label: t('sites.health.fine', { count: summary.fine }) })
  if (summary.attention > 0)
    segments.push({
      key: 'attention',
      sign: summary.red > 0 ? 'red' : 'yellow',
      label: t('sites.health.attention', { count: summary.attention }),
    })
  if (paused > 0) segments.push({ key: 'paused', sign: 'grey', label: t('sites.health.paused', { count: paused }) })
  if (unchecked > 0) segments.push({ key: 'unchecked', sign: 'grey', label: t('sites.health.unchecked', { count: unchecked }) })
  const segment = (selected: boolean) =>
    cn(
      'pointer-coarse:min-h-11 focus-visible:ring-ring/50 inline-flex items-center gap-1.5 px-2 py-1 text-sm outline-none transition-colors focus-visible:ring-2',
      selected ? 'bg-accent text-accent-foreground font-medium' : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground',
    )
  return (
    <section
      aria-label={t('sites.health.label')}
      className="flex flex-wrap items-center gap-x-1 gap-y-1 border-b pb-1.5 text-sm"
    >
      {segments.map((seg, i) => (
        <Fragment key={seg.key}>
          {i > 0 && (
            <span aria-hidden="true" className="text-muted-foreground/50">
              ·
            </span>
          )}
          <button type="button" aria-pressed={active === seg.key} className={cn(segment(active === seg.key), (seg.sign === 'red' || seg.sign === 'yellow') && tone[seg.sign])} onClick={() => go(seg.key)}>
            <HealthSign status={seg.sign} />
            {seg.label}
          </button>
        </Fragment>
      ))}
      <Button type="button" variant="ghost" size="sm" className="text-muted-foreground ms-auto" disabled={checking} onClick={() => check.mutate()}>
        <RefreshCw aria-hidden="true" className={cn('size-4', checking && 'animate-spin motion-reduce:animate-none')} />
        {checking ? t('sites.health.checking') : t('sites.health.checkNow')}
      </Button>
    </section>
  )
}
