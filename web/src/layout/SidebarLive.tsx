import { useId, useState } from 'react'
import { DatabaseBackup, Mail } from 'lucide-react'
import { Link } from 'react-router'
import { SidebarGroup, SidebarGroupLabel, SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from '@/components/ui/sidebar'
import { useDashboard, useSiteHealth } from '@/api/hooks'
import type { Connection } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { getBusinessTimeZone } from '@/lib/format'
import { cn } from '@/lib/utils'
import { CloudflareIcon } from '@/ui/brand-icon'
import { HealthSign } from '@/ui/health-strip'
import { useSheetNav } from '@/ui/nav'

// What is always in view: the traffic of the week, its busiest sites and the connected services. All of it
// comes with the answer for the start page, so nothing more is asked of the server.

// None, then four steps of neutral ink (ADR-0026: the accent colour is kept for the primary action).
const steps = ['bg-sidebar-foreground/10', 'bg-sidebar-foreground/25', 'bg-sidebar-foreground/45', 'bg-sidebar-foreground/65', 'bg-sidebar-foreground/90'] as const
const step = (n: number, top: number) => steps[n <= 0 ? 0 : Math.min(4, Math.ceil((n / top) * 4))]

const blank = Array.from({ length: 7 }, () => Array.from({ length: 24 }, () => 0))

/** Requests of the last 7 days: a row for each day, a column for each hour. Pointing at an hour shows its number. */
export function SidebarTraffic() {
  const { t, lang } = useI18n()
  const { setOpenMobile } = useSidebar()
  const { data } = useDashboard()
  const descriptionId = useId()
  const [at, setAt] = useState<{ day: number; hour: number } | null>(null)
  if (data?.sites.total === 0) return null
  const heat = data?.heat ?? blank
  const top = Math.max(1, ...heat.flat())
  const week = data?.traffic.week
  const pointed = at && week ? heat[at.day]![at.hour]! : undefined
  const number = new Intl.NumberFormat(lang)
  const total = week ? number.format(week.requests) : ''
  // Millions in full would leave no room for what they are.
  const short = week && week.requests >= 1e6 ? new Intl.NumberFormat(lang, { notation: 'compact', maximumFractionDigits: 2 }).format(week.requests) : total
  const zone = getBusinessTimeZone()
  const dayFormat: Intl.DateTimeFormatOptions = { weekday: 'short', ...(zone ? { timeZone: zone } : {}) }
  const dayLabel = new Intl.DateTimeFormat(lang, dayFormat)
  return (
    <SidebarGroup className="group-data-[collapsible=icon]:hidden">
      <Link
        to="/"
        aria-label={t('sidebar.summary', { count: total })}
        aria-describedby={week ? descriptionId : undefined}
        aria-busy={!data}
        onClick={() => setOpenMobile(false)}
        className="hover:bg-sidebar-accent/70 focus-visible:ring-sidebar-ring grid gap-2.5 border p-3 outline-none focus-visible:ring-2"
      >
        <span className="flex min-w-0 items-baseline justify-between gap-2">
          <span className="text-xl leading-7 font-semibold tabular-nums">{pointed !== undefined ? number.format(pointed) : short || ' '}</span>
          <span className="text-muted-foreground truncate text-xs">
            {at && week
              ? `${new Intl.DateTimeFormat(lang, dayFormat).format(new Date(week.points[at.day]!.at))} ${String(at.hour).padStart(2, '0')}:00`
              : `${t('sidebar.requests')} · ${t('dashboard.traffic.week')}`}
          </span>
        </span>
        <span aria-hidden="true" className="grid gap-px" onPointerLeave={() => setAt(null)}>
          {heat.map((hours, day) => (
            <span key={day} className="flex">
              {hours.map((n, hour) => (
                // The gap belongs to the cell, so that the number does not flicker on the way.
                <span key={hour} data-hour="" className="min-w-0 flex-1 p-px" onPointerEnter={() => setAt(n < 0 ? null : { day, hour })}>
                  <span className={cn('block aspect-square', n < 0 ? 'opacity-0' : step(n, top), at?.day === day && at.hour === hour && 'outline-foreground outline')} />
                </span>
              ))}
            </span>
          ))}
        </span>
        <span aria-hidden="true" className="text-muted-foreground flex justify-between text-[0.6875rem] leading-none tabular-nums [@media(max-height:660px)]:hidden">
          {['00', '06', '12', '18', '23'].map((h) => (
            <span key={h}>{h}</span>
          ))}
        </span>
        <span aria-hidden="true" className="text-muted-foreground flex items-center justify-end gap-1 text-[0.6875rem] leading-none [@media(max-height:660px)]:hidden">
          {t('sidebar.low')}
          {steps.map((s) => (
            <span key={s} className={cn('size-2', s)} />
          ))}
          {t('sidebar.high')}
        </span>
      </Link>
      {week && (
        <p id={descriptionId} className="sr-only">
          {heat
            .map((hours, day) => {
              let sum = 0
              let peak = -1
              let peakHour = 0
              hours.forEach((n, hour) => {
                if (n < 0) return
                sum += n
                if (n > peak) {
                  peak = n
                  peakHour = hour
                }
              })
              const date = new Date(week.points[day]?.at ?? week.points[0]?.at ?? 0)
              return t('sidebar.daySummary', {
                day: dayLabel.format(date),
                count: number.format(sum),
                hour: `${String(peakHour).padStart(2, '0')}:00`,
              })
            })
            .join(' ')}
        </p>
      )}
    </SidebarGroup>
  )
}

function Trend({ days }: { days: number[] }) {
  const top = Math.max(1, ...days)
  const points = days.map((n, i) => `${(i / Math.max(1, days.length - 1)) * 100},${100 - (n / top) * 100}`).join(' ')
  return (
    // The menu button gives the icons right inside it their size; this is none.
    <span aria-hidden="true" className="h-3.5 w-12 shrink-0">
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" className="size-full overflow-visible">
        <polyline points={points} fill="none" className="stroke-muted-foreground" strokeWidth="1.5" strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
      </svg>
    </span>
  )
}

/** The three busiest sites of the week with their days as a line. A click opens the site. On a low screen
 * their place goes to the services, which are always in view. */
export function SidebarBusiest() {
  const { t, lang } = useI18n()
  const { setOpenMobile } = useSidebar()
  const nav = useSheetNav()
  const { data } = useDashboard()
  const list = data?.traffic.week.busiest.slice(0, 3) ?? []
  if (list.length === 0) return null
  const compact = new Intl.NumberFormat(lang, { notation: 'compact', maximumSignificantDigits: 3 })
  return (
    <SidebarGroup className="pb-0 [@media(max-height:800px)]:hidden group-data-[collapsible=icon]:hidden">
      <SidebarGroupLabel>{t('dashboard.busiest')}</SidebarGroupLabel>
      <SidebarMenu aria-label={t('dashboard.busiest')}>
        {list.map((b) => (
          <SidebarMenuItem key={b.id}>
            <SidebarMenuButton
              className="pointer-coarse:min-h-11"
              aria-label={t('sidebar.site', { name: b.name, count: new Intl.NumberFormat(lang).format(b.requests) })}
              onClick={() => {
                setOpenMobile(false)
                nav.open({ site: b.id, panel: '', dir: '', file: '' })
              }}
            >
              <span className="min-w-0 flex-1 truncate">{b.name}</span>
              {b.days && <Trend days={b.days} />}
              <span className="text-muted-foreground w-12 shrink-0 text-end text-xs tabular-nums">{compact.format(b.requests)}</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        ))}
      </SidebarMenu>
    </SidebarGroup>
  )
}

const services = { cloudflare: CloudflareIcon, backups: DatabaseBackup, mail: Mail } as const
const signs = { ok: 'ok', problem: 'red', off: 'grey' } as const satisfies Record<Connection['state'], string>

/** The services the panel works with and how they are. A click leads to their settings. */
export function SidebarConnections() {
  const { t } = useI18n()
  const { setOpenMobile } = useSidebar()
  const { data } = useDashboard()
  if (!data?.connections) return null
  return (
    <SidebarGroup className="mt-auto">
      <SidebarGroupLabel>{t('sidebar.connections')}</SidebarGroupLabel>
      <SidebarMenu aria-label={t('sidebar.connections')}>
        {data.connections.map((c) => {
          const Icon = services[c.kind]
          const name = t(`sidebar.connection.${c.kind}`)
          const label = `${name}: ${t(`sidebar.state.${c.state}`)}`
          return (
            <SidebarMenuItem key={c.kind}>
              <SidebarMenuButton asChild tooltip={label} className="pointer-coarse:min-h-11">
                <Link to={`/settings/${c.kind}`} aria-label={label} title={t(`sidebar.state.${c.state}`)} onClick={() => setOpenMobile(false)}>
                  <Icon />
                  <span className="min-w-0 flex-1 truncate">{name}</span>
                  {c.state !== 'ok' && (
                    <span className={cn('truncate text-xs group-data-[collapsible=icon]:hidden', c.state === 'problem' ? 'font-medium text-[var(--status-bad-fg)]' : 'text-muted-foreground')}>
                      {t(`sidebar.state.${c.state}`)}
                    </span>
                  )}
                  <HealthSign status={signs[c.state]} className="group-data-[collapsible=icon]:absolute group-data-[collapsible=icon]:end-0.5 group-data-[collapsible=icon]:top-0.5 group-data-[collapsible=icon]:size-2" />
                </Link>
              </SidebarMenuButton>
            </SidebarMenuItem>
          )
        })}
      </SidebarMenu>
    </SidebarGroup>
  )
}

/** Attention count with a sign when some sites need attention; the total site count otherwise. */
export function SitesBadge({ count }: { count: number }) {
  const { t } = useI18n()
  const summary = useSiteHealth().data?.summary
  const attention = summary?.attention ?? 0
  const label = t('sidebar.attention', { count: attention, total: count })
  return (
    <span className="flex items-center gap-1.5">
      {attention > 0 ? (
        <>
          <span role="img" aria-label={label} title={label}>
            <HealthSign status={summary?.red ? 'red' : 'yellow'} />
          </span>
          <span aria-hidden="true">{attention}</span>
        </>
      ) : (
        count
      )}
    </span>
  )
}
