import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { CalendarCheck, CalendarClock, CalendarPlus, CalendarX, ChevronRight, CircleArrowUp, DatabaseBackup, GitBranch, Globe, Mail, Plus, type LucideIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useCloudflareAccounts, useDashboard, useSites } from '@/api/hooks'
import type { Dashboard, DashboardEvent, LoadPoint } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { Language } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDate, formatDateTime, getBusinessTimeZone } from '@/lib/format'
import { cn } from '@/lib/utils'
import { ExtendDialog } from '@/sheets/ActionSheets'
import { BarChart, ShareLine } from '@/ui/charts'
import { ErrorAlert } from '@/ui/form'
import { HealthSign, HealthStrip } from '@/ui/health-strip'
import { useSheetNav } from '@/ui/nav'
import { PageHeader } from '@/ui/page'
import { StatusText } from '@/ui/status'
import { KeyBackupNotice } from './KeyBackup'
import { TwoFactorNotice } from './TwoFactor'
import { McpConfirmationsNotice } from './McpConfirmations'

const compact = (lang: Language, n: number) => new Intl.NumberFormat(lang, { notation: 'compact', maximumFractionDigits: 1 }).format(n)
const percent = (lang: Language, share: number, digits = 0) => new Intl.NumberFormat(lang, { style: 'percent', maximumFractionDigits: digits }).format(share)

/** The first page: how many sites, what visitors ask for, how the server is and what needs a look. */
export function DashboardPage() {
  const { t } = useI18n()
  const { open } = useSheetNav()
  const query = useDashboard()
  const data = query.data
  const add = (
    <Button onClick={() => open({ new: '1' })}>
      <Plus aria-hidden="true" />
      {t('sites.new')}
    </Button>
  )
  return (
    <>
      <PageHeader title={t('nav.dashboard')} description={t('dashboard.subtitle')} actions={add} />
      <KeyBackupNotice />
      <TwoFactorNotice />
      <McpConfirmationsNotice />
      {query.isError && !data && (
        <div className="grid gap-3">
          <ErrorAlert message={errorMessage(t, query.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void query.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      )}
      {query.isPending && (
        <div className="grid gap-4">
          <div className="grid grid-cols-2 gap-4 xl:grid-cols-4">
            {[0, 1, 2, 3].map((i) => (
              <Skeleton key={i} className="h-24" />
            ))}
          </div>
          <Skeleton className="h-80" />
        </div>
      )}
      {data && data.sites.total === 0 && (
        <Card className="grid place-items-center gap-3 px-6 py-16 text-center">
          <Globe aria-hidden="true" className="text-muted-foreground size-8" />
          <p className="font-medium">{t('sites.emptyTitle')}</p>
          <p className="text-muted-foreground max-w-sm text-sm">{t('sites.empty')}</p>
          {add}
        </Card>
      )}
      {data && data.sites.total > 0 && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
          <HealthStrip />
          <Numbers data={data} />
          <div className="grid grid-cols-[minmax(0,1fr)] gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
            <Traffic data={data} />
            <Server data={data} />
          </div>
          <div className="grid grid-cols-[minmax(0,1fr)] gap-4 xl:grid-cols-2">
            <Ending data={data} />
            <Events events={data.events} />
          </div>
        </div>
      )}
    </>
  )
}

function Panel({ title, action, children }: { title: string; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <Card className="content-start gap-4 p-4">
      <div className="flex min-h-8 flex-wrap items-center justify-between gap-2">
        <h2 className="text-sm font-semibold">{title}</h2>
        {action}
      </div>
      {children}
    </Card>
  )
}

function Numbers({ data }: { data: Dashboard }) {
  const { t, lang } = useI18n()
  const { sites, renewals } = data
  const states = (['active', 'suspended', 'maintenance'] as const).filter((s) => sites[s] > 0)
  // Icons in the muted text colour; only a count that is a warning or a problem gets a status dot.
  const tiles: { icon: LucideIcon; label: string; value: number; detail?: string; to: string; kind?: 'warn' | 'bad' }[] = [
    { icon: Globe, label: t('dashboard.sites'), value: sites.total, detail: states.map((s) => t(`dashboard.sites.${s}`, { count: sites[s] })).join(' · '), to: '/sites' },
    { icon: CalendarCheck, label: t('dashboard.running'), value: renewals.ok + renewals.due_soon, to: '/sites' },
    { icon: CalendarClock, label: t('dashboard.dueSoon'), value: renewals.due_soon, to: '/sites?show=due_soon', kind: renewals.due_soon ? 'warn' : undefined },
    { icon: CalendarX, label: t('dashboard.expired'), value: renewals.expired, to: '/sites?show=expired', kind: renewals.expired ? 'bad' : undefined },
  ]
  return (
    <ul className="grid grid-cols-2 gap-4 xl:grid-cols-4">
      {tiles.map(({ icon: Icon, label, value, detail, to, kind }) => (
        <li key={label} className="contents">
          <Link to={to} className="bg-card hover:bg-accent/60 focus-visible:ring-ring/50 grid content-start gap-1 border p-4 outline-none focus-visible:ring-[3px]">
            <span className="text-muted-foreground flex items-start justify-between gap-2 text-sm">
              {label}
              <Icon aria-hidden="true" className="size-[18px] shrink-0" />
            </span>
            <span className="flex items-center gap-2 text-3xl font-semibold">
              {kind && <span aria-hidden="true" className={cn('size-2 shrink-0', kind === 'warn' ? 'bg-[var(--status-warn)]' : 'bg-[var(--status-bad)]')} />}
              {new Intl.NumberFormat(lang).format(value)}
            </span>
            {detail && <span className="text-muted-foreground text-xs">{detail}</span>}
          </Link>
        </li>
      ))}
    </ul>
  )
}

const periods = ['day', 'week', 'month'] as const
type Period = (typeof periods)[number]

function Traffic({ data }: { data: Dashboard }) {
  const { t, lang } = useI18n()
  const { open } = useSheetNav()
  const cloudflare = (useCloudflareAccounts().data ?? []).length > 0
  const [period, setPeriod] = useState<Period>('day')
  const view = data.traffic[period]
  const full = new Intl.NumberFormat(lang)
  const zone = getBusinessTimeZone()
  const time = (at: number, options: Intl.DateTimeFormatOptions) =>
    new Intl.DateTimeFormat(lang, zone ? { ...options, timeZone: zone } : options).format(new Date(at))
  const bars = view.points.map((p, i) => ({
    value: p.requests,
    text: `${full.format(p.requests)} · ${formatBytes(lang, p.bytes)}`,
    label: period === 'day' ? time(p.at, { weekday: 'short', hour: '2-digit', minute: '2-digit' }) : time(p.at, { weekday: 'short', day: 'numeric', month: 'short' }),
    tick:
      period === 'day'
        ? i % 6 === 2
          ? time(p.at, { hour: '2-digit', minute: '2-digit' })
          : undefined
        : period === 'week'
          ? time(p.at, { weekday: 'short' })
          : i % 7 === 3
            ? time(p.at, { day: 'numeric', month: 'short' })
            : undefined,
  }))
  const numbers = [
    { label: t('dashboard.traffic.requests'), value: compact(lang, view.requests) },
    { label: t('dashboard.traffic.bytes'), value: formatBytes(lang, view.bytes) },
    { label: t('dashboard.traffic.errors'), value: percent(lang, view.requests ? view.errors / view.requests : 0, 1) },
  ]
  return (
    <Panel
      title={t('dashboard.traffic')}
      action={
        <div role="group" aria-label={t('dashboard.traffic.period')} className="flex border">
          {periods.map((p) => (
            <button
              key={p}
              type="button"
              aria-pressed={p === period}
              onClick={() => setPeriod(p)}
              className={cn('focus-visible:ring-ring/50 pointer-coarse:min-h-11 px-3 py-1 text-xs outline-none focus-visible:ring-[3px]', p === period ? 'bg-accent text-accent-foreground font-medium' : 'text-muted-foreground hover:bg-accent/60')}
            >
              {t(`dashboard.traffic.${p}`)}
            </button>
          ))}
        </div>
      }
    >
      <dl className="flex flex-wrap gap-x-8 gap-y-2">
        {numbers.map(({ label, value }) => (
          <div key={label} className="grid">
            <dt className="text-muted-foreground text-xs">{label}</dt>
            <dd className="text-xl font-semibold">{value}</dd>
          </div>
        ))}
      </dl>
      {view.requests === 0 ? (
        <p className="text-muted-foreground border py-16 text-center text-sm">{t('dashboard.traffic.none')}</p>
      ) : (
        <BarChart title={t('dashboard.traffic')} bars={bars} format={(n) => compact(lang, n)} headers={[t('dashboard.traffic.time'), t('dashboard.traffic.requests')]} />
      )}
      {view.busiest.length > 0 && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-1">
          <h3 className="text-muted-foreground text-xs">{t('dashboard.busiest')}</h3>
          <ul className="grid grid-cols-[minmax(0,1fr)] gap-x-6 sm:grid-cols-[repeat(2,minmax(0,1fr))]">
            {view.busiest.map((b) => (
              <li key={b.id}>
                <button type="button" onClick={() => open({ site: b.id })} className="hover:bg-accent/60 focus-visible:ring-ring/50 pointer-coarse:min-h-11 relative flex w-full items-center justify-between gap-3 px-2 py-1.5 text-start text-sm outline-none focus-visible:ring-[3px]">
                  <span aria-hidden="true" className="bg-muted absolute inset-y-0.5 start-0" style={{ width: `${(b.requests / view.busiest[0]!.requests) * 100}%` }} />
                  <span className="relative min-w-0 truncate">{b.name}</span>
                  <span className="text-muted-foreground relative shrink-0 text-xs tabular-nums">
                    {compact(lang, b.requests)} · {formatBytes(lang, b.bytes)}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
      {cloudflare && <p className="text-muted-foreground text-xs">{t('dashboard.traffic.cloudflare')}</p>}
    </Panel>
  )
}

function Server({ data }: { data: Dashboard }) {
  const { t, lang } = useI18n()
  const { points, jobs, sites_bytes: size } = data.server
  // A sample counts once it read anything; until then the card only says when numbers come.
  const valid = points.filter((p) => p.cpu >= 0 || p.mem_total > 0 || p.disk_total > 0)
  const last = valid.at(-1)
  const action = (jobs > 0 || last) && (
    <span className="flex items-center gap-3">
      {jobs > 0 && <StatusText kind="info">{t('dashboard.server.jobs', { count: jobs })}</StatusText>}
      {last && <span className="text-muted-foreground text-xs tabular-nums">{t('dashboard.server.at', { time: new Intl.DateTimeFormat(lang, { hour: '2-digit', minute: '2-digit' }).format(new Date(last.at)) })}</span>}
    </span>
  )
  return (
    <Panel title={t('dashboard.server')} action={action}>
      {!last ? (
        <p className="text-muted-foreground text-sm">{t('dashboard.server.wait')}</p>
      ) : (
        <div className="grid gap-5">
          {points.some((p) => p.cpu >= 0) && <Meter label={t('dashboard.server.cpu')} points={points} share={(p) => (p.cpu >= 0 ? p.cpu : null)} />}
          {last.mem_total > 0 && <Meter label={t('dashboard.server.memory')} points={points} share={(p) => (p.mem_total > 0 ? (p.mem_used / p.mem_total) * 100 : null)} amount={(p) => [p.mem_used, p.mem_total]} />}
          {last.disk_total > 0 && <Meter label={t('dashboard.server.disk')} points={points} share={(p) => (p.disk_total > 0 ? (p.disk_used / p.disk_total) * 100 : null)} amount={(p) => [p.disk_used, p.disk_total]} />}
          {!!size && <p className="text-muted-foreground text-xs">{t('dashboard.server.sites', { size: formatBytes(lang, size) })}</p>}
          {last.mem_total === 0 && <p className="text-muted-foreground text-xs">{t('dashboard.server.unknown')}</p>}
        </div>
      )}
    </Panel>
  )
}

/** One number of the server now, and its line over the last 24 hours. */
function Meter({ label, points, share, amount }: { label: string; points: LoadPoint[]; share: (p: LoadPoint) => number | null; amount?: (p: LoadPoint) => [number, number] }) {
  const { t, lang } = useI18n()
  const [at, setAt] = useState<number | null>(null)
  const pointed = at === null ? undefined : points[at]
  const p = pointed ?? points.at(-1)!
  const value = share(p)
  const kind = value === null || value < 80 ? null : value < 92 ? 'warn' : 'bad'
  const parts = amount?.(p)
  const values = points.map(share)
  const numbers = values.filter((v): v is number => v !== null)
  const summary =
    numbers.length === 0
      ? t('dashboard.server.shareEmpty', { label })
      : t('dashboard.server.shareSummary', {
          label,
          min: percent(lang, Math.min(...numbers) / 100, 1),
          max: percent(lang, Math.max(...numbers) / 100, 1),
          last: percent(lang, numbers.at(-1)! / 100, 1),
        })
  return (
    <div className="grid gap-1.5">
      <div className="flex items-baseline justify-between gap-3">
        <span className="text-muted-foreground text-sm">{label}</span>
        <span className="flex items-baseline gap-2">
          <span className="text-muted-foreground text-xs">
            {pointed ? t('dashboard.server.at', { time: new Intl.DateTimeFormat(lang, { hour: '2-digit', minute: '2-digit' }).format(new Date(p.at)) }) : parts && t('dashboard.server.of', { used: formatBytes(lang, parts[0]), total: formatBytes(lang, parts[1]) })}
          </span>
          {kind && !pointed ? <StatusText kind={kind}>{percent(lang, value! / 100)}</StatusText> : <span className="font-semibold tabular-nums">{value === null ? '–' : percent(lang, value / 100)}</span>}
        </span>
      </div>
      <ShareLine values={values} onPoint={setAt} summary={summary} />
    </div>
  )
}

function Ending({ data }: { data: Dashboard }) {
  const { t, lang } = useI18n()
  const { open } = useSheetNav()
  const sites = useSites().data
  const [extending, setExtending] = useState<string | null>(null)
  const site = sites?.find((s) => s.id === extending)
  return (
    <Panel title={t('dashboard.ending')}>
      {site && <ExtendDialog site={site} open onOpenChange={(o) => !o && setExtending(null)} />}
      <ul className="divide-y border-t">
        {data.ending.map((s) => (
          <li key={s.id} className="flex items-center gap-1">
            <button type="button" onClick={() => open({ site: s.id, panel: 'subscription' })} className="hover:bg-accent/60 focus-visible:ring-ring/50 flex min-w-0 flex-1 items-center gap-3 py-2.5 text-start text-sm outline-none focus-visible:ring-[3px]">
              <span className="grid min-w-0 flex-1">
                <span className="truncate font-medium">{s.name}</span>
                <span className="text-muted-foreground truncate text-xs">
                  {s.domain} · {formatDate(lang, s.expires_on)}
                </span>
              </span>
              <span className="grid shrink-0 justify-items-end gap-1">
                <StatusText kind={s.days_left < 0 ? 'bad' : s.days_left <= 30 ? 'warn' : 'muted'}>{s.days_left < 0 ? t('site.renewal.expired', { count: -s.days_left }) : t('subscription.daysLeft', { count: s.days_left })}</StatusText>
                {s.owner_told && <span className="text-muted-foreground text-xs">{t('dashboard.ending.told')}</span>}
              </span>
              <ChevronRight aria-hidden="true" className="text-muted-foreground/70 size-4 shrink-0" />
            </button>
            {s.days_left <= 30 && (
              <Button type="button" variant="outline" size="icon" aria-label={`${t('site.extend')}: ${s.name}`} title={t('site.extend')} onClick={() => setExtending(s.id)}>
                <CalendarPlus aria-hidden="true" />
              </Button>
            )}
          </li>
        ))}
      </ul>
    </Panel>
  )
}

const eventIcon: Record<DashboardEvent['kind'], LucideIcon> = { backup_failed: DatabaseBackup, update_failed: CircleArrowUp, deploy_failed: GitBranch, forms_failed: Mail }

function Events({ events }: { events: DashboardEvent[] }) {
  const { t, lang } = useI18n()
  const { open } = useSheetNav()
  const navigate = useNavigate()
  const go = (e: DashboardEvent) => {
    if (e.kind === 'backup_failed') void navigate('/settings/backups')
    else if (e.kind === 'update_failed') void navigate('/settings/update')
    else open({ site: e.site_id!, panel: e.kind === 'forms_failed' ? 'forms' : 'git' })
  }
  return (
    <Panel title={t('dashboard.events')}>
      {events.length === 0 ? (
        <p className="text-sm">
          <StatusText kind="ok">{t('dashboard.events.none')}</StatusText>
        </p>
      ) : (
        <ul className="divide-y border-t">
          {events.map((e, i) => {
            const Icon = eventIcon[e.kind]
            return (
              <li key={i}>
                <button type="button" onClick={() => go(e)} className="hover:bg-accent/60 focus-visible:ring-ring/50 flex w-full items-center gap-3 py-2.5 text-start text-sm outline-none focus-visible:ring-[3px]">
                  <Icon aria-hidden="true" className="text-muted-foreground size-[18px] shrink-0" />
                  <span className="grid min-w-0 flex-1">
                    <span className="flex min-w-0 items-center gap-1.5 font-medium text-[var(--status-bad-fg)]">
                      <HealthSign status="red" />
                      <span className="truncate">{e.kind === 'forms_failed' ? t('dashboard.event.forms_failed', { count: e.count ?? 0 }) : t(`dashboard.event.${e.kind}`)}</span>
                    </span>
                    <span className="text-muted-foreground truncate text-xs">{[e.name, e.at && formatDateTime(lang, e.at)].filter(Boolean).join(' · ')}</span>
                  </span>
                  <ChevronRight aria-hidden="true" className="text-muted-foreground/70 size-4 shrink-0" />
                </button>
              </li>
            )
          })}
        </ul>
      )}
    </Panel>
  )
}
