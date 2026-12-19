import { Check, Minus, RefreshCw, TriangleAlert, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import type { SiteHealth, SiteHealthStatus, SiteHealthSummary } from '@/api/types'
import type { MessageKey, Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'

const signs = {
  ok: { Icon: Check, box: 'bg-[var(--status-ok)] text-white' },
  red: { Icon: X, box: 'bg-[var(--status-bad)] text-white' },
  yellow: { Icon: TriangleAlert, box: 'bg-[var(--status-warn)] text-white' },
  grey: { Icon: Minus, box: 'bg-muted-foreground/25 text-foreground' },
} as const

/** The small sign a site carries in the list: shape and colour say how it is. */
export function HealthSign({ status, className }: { status: SiteHealthStatus; className?: string }) {
  const { Icon, box } = signs[status]
  return (
    <span aria-hidden="true" className={cn('flex size-3.5 shrink-0 items-center justify-center rounded-[3px]', box, className)}>
      <Icon className="size-2.5" strokeWidth={3.5} />
    </span>
  )
}

/** One short reason for a site's sign, translated from the API's code. */
export function healthReason(t: Translate, health: SiteHealth | undefined): string {
  if (!health) return ''
  if (health.status === 'ok') return t('health.reason.ok')
  const key = `health.reason.${health.reason ?? ''}` as MessageKey
  const text = t(key)
  return text === key ? t('health.reason.unknown') : text
}

export function HealthLine({ health }: { health?: SiteHealth }) {
  const { t } = useI18n()
  if (!health) return null
  return (
    <span className="flex min-w-0 items-center gap-1.5" title={healthReason(t, health)}>
      <HealthSign status={health.status} />
      <span className="truncate text-xs">{healthReason(t, health)}</span>
    </span>
  )
}

export type HealthFilter = 'all' | 'fine' | 'attention' | 'neutral'

/** The narrow strip over the list of sites: how many are fine, how many need a look, and a
 * Check now button that queues the stored checks a few at a time. A click filters the list. */
export function HealthStrip({
  summary,
  filter,
  onFilter,
  checking,
  onCheck,
}: {
  summary: SiteHealthSummary
  filter: HealthFilter
  onFilter: (filter: HealthFilter) => void
  checking: boolean
  onCheck: () => void
}) {
  const { t } = useI18n()
  const toggle = (next: HealthFilter) => onFilter(filter === next ? 'all' : next)
  const segment = (active: boolean) =>
    cn(
      'pointer-coarse:min-h-11 focus-visible:ring-ring/50 inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-sm outline-none transition-colors focus-visible:ring-2',
      active ? 'bg-accent text-accent-foreground font-medium' : 'hover:bg-accent/60',
    )
  return (
    <section
      aria-label={t('sites.health.label')}
      className="mb-3 flex flex-wrap items-center gap-x-2 gap-y-1 border-y py-1.5 text-sm"
    >
      <button type="button" aria-pressed={filter === 'fine'} className={segment(filter === 'fine')} onClick={() => toggle('fine')}>
        <HealthSign status="ok" />
        {t('sites.health.fine', { count: summary.fine })}
      </button>
      <span aria-hidden="true" className="text-muted-foreground/50">
        ·
      </span>
      <button type="button" aria-pressed={filter === 'attention'} className={segment(filter === 'attention')} onClick={() => toggle('attention')}>
        <HealthSign status={summary.red > 0 ? 'red' : 'yellow'} />
        {t('sites.health.attention', { count: summary.attention })}
      </button>
      {summary.neutral > 0 && (
        <>
          <span aria-hidden="true" className="text-muted-foreground/50">
            ·
          </span>
          <button type="button" aria-pressed={filter === 'neutral'} className={segment(filter === 'neutral')} onClick={() => toggle('neutral')}>
            <HealthSign status="grey" />
            {t('sites.health.neutral', { count: summary.neutral })}
          </button>
        </>
      )}
      <Button type="button" variant="ghost" size="sm" className="ms-auto" disabled={checking} onClick={onCheck}>
        <RefreshCw aria-hidden="true" className={cn('size-4', checking && 'animate-spin motion-reduce:animate-none')} />
        {checking ? t('sites.health.checking') : t('sites.health.checkNow')}
      </Button>
    </section>
  )
}
