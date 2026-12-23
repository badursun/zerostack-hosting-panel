import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'
import { ChevronLeft, ChevronRight, Globe, Plus, Search } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useSiteHealth, useSites } from '@/api/hooks'
import type { Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDate } from '@/lib/format'
import { ErrorAlert } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { PageHeader } from '@/ui/page'
import { Select } from '@/ui/select'
import { HealthLine } from '@/ui/health-strip'
import { SiteAvatar, StatusText } from '@/ui/status'

const filters = ['all', 'active', 'suspended', 'maintenance', 'due_soon', 'expired', 'fine', 'attention', 'paused', 'unchecked', 'neutral'] as const
type Filter = (typeof filters)[number]
type Sort = 'name' | 'expires' | 'created'

const PAGE_SIZE = 20

function primary(s: Site) {
  return s.domains.find((d) => d.primary) ?? s.domains[0]
}

/** The end date; when it is near or past, how near, in the status colour (the date is its title). */
function Expires({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const date = formatDate(lang, site.expires_on)
  if (site.renewal === 'expired')
    return (
      <span title={date}>
        <StatusText kind="bad">{t('site.renewal.expired', { count: -site.days_left })}</StatusText>
      </span>
    )
  if (site.renewal === 'due_soon')
    return (
      <span title={date}>
        <StatusText kind="warn">{t('site.renewal.dueSoon', { count: site.days_left })}</StatusText>
      </span>
    )
  return <span className="text-muted-foreground text-[13px] tabular-nums">{date}</span>
}

export function SitesPage() {
  const { t, lang } = useI18n()
  const { open } = useSheetNav()
  const sites = useSites()
  const health = useSiteHealth()
  const healthMap = useMemo(() => new Map((health.data?.sites ?? []).map((h) => [h.site_id, h])), [health.data])
  const [query, setQuery] = useState('')
  // In the address, so that the overview can lead to a filtered list.
  const [params, setParams] = useSearchParams()
  const filter = filters.find((f) => f === params.get('show')) ?? 'all'
  const setFilter = (next: Filter) =>
    setParams(
      (prev) => {
        const p = new URLSearchParams(prev)
        if (next === 'all') p.delete('show')
        else p.set('show', next)
        return p
      },
      { replace: true },
    )
  const [sort, setSort] = useState<Sort>('name')
  const listKey = `${query}\u0000${filter}\u0000${sort}`
  const [paging, setPaging] = useState({ key: listKey, page: 1 })
  const page = paging.key === listKey ? paging.page : 1
  const setPage = (next: number) => setPaging({ key: listKey, page: next })

  const list = useMemo(() => {
    const q = query.trim().toLowerCase()
    const out = (sites.data ?? []).filter((s) => {
      if (q && !s.name.toLowerCase().includes(q) && !s.domains.some((d) => d.display.toLowerCase().includes(q) || d.name.includes(q)))
        return false
      if (filter === 'active' || filter === 'suspended' || filter === 'maintenance') return s.state === filter
      if (filter === 'due_soon' || filter === 'expired') return s.renewal === filter
      if (filter === 'fine' || filter === 'attention' || filter === 'paused' || filter === 'unchecked' || filter === 'neutral') {
        const h = healthMap.get(s.id)
        if (!h) return false
        if (filter === 'fine') return h.status === 'ok'
        if (filter === 'attention') return h.status === 'red' || h.status === 'yellow'
        if (filter === 'neutral') return h.status === 'grey'
        const paused = h.reason === 'suspended' || h.reason === 'maintenance'
        return h.status === 'grey' && (filter === 'paused' ? paused : !paused)
      }
      return true
    })
    return out.toSorted((a, b) =>
      sort === 'expires' ? a.expires_on.localeCompare(b.expires_on) : sort === 'created' ? b.created_at - a.created_at : a.name.localeCompare(b.name, lang),
    )
  }, [sites.data, healthMap, query, filter, sort, lang])

  const total = sites.data?.length ?? 0
  const pageCount = Math.max(1, Math.ceil(list.length / PAGE_SIZE))
  const current = Math.min(page, pageCount)
  const visible = list.slice((current - 1) * PAGE_SIZE, current * PAGE_SIZE)
  return (
    <>
      <PageHeader
        title={t('sites.title')}
        description={t('sites.subtitle', { count: total })}
        actions={
          <Button onClick={() => open({ new: '1' })}>
            <Plus aria-hidden="true" />
            {t('sites.new')}
          </Button>
        }
      />
      <Card className="gap-0 overflow-hidden py-0">
        <div className="flex flex-wrap items-center gap-2 border-b p-3">
          <div className="relative min-w-48 flex-1">
            <Search aria-hidden="true" className="text-muted-foreground absolute start-2.5 top-1/2 size-4 -translate-y-1/2" />
            <Input
              type="search"
              className="ps-8"
              aria-label={t('sites.search')}
              placeholder={t('sites.search')}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </div>
          <Select
            aria-label={t('sites.filter')}
            className="w-fit"
            value={filter}
            onChange={(value) => setFilter(value as Filter)}
            options={[
              { value: 'all', label: t('sites.filter.all') },
              { value: 'active', label: t('site.state.active') },
              { value: 'suspended', label: t('site.state.suspended') },
              { value: 'maintenance', label: t('site.state.maintenance') },
              { value: 'due_soon', label: t('sites.filter.dueSoon') },
              { value: 'expired', label: t('sites.filter.expired') },
              { value: 'fine', label: t('sites.filter.fine') },
              { value: 'attention', label: t('sites.filter.attention') },
              { value: 'paused', label: t('sites.filter.paused') },
              { value: 'unchecked', label: t('sites.filter.unchecked') },
              ...(filter === 'neutral' ? [{ value: 'neutral', label: t('sites.filter.neutral') }] : []),
            ]}
          />
          <Select
            aria-label={t('sites.sort')}
            className="w-fit"
            value={sort}
            onChange={(value) => setSort(value as Sort)}
            options={[
              { value: 'name', label: t('sites.sort.name') },
              { value: 'expires', label: t('sites.sort.expires') },
              { value: 'created', label: t('sites.sort.created') },
            ]}
          />
        </div>

        {sites.isError && (
          <div className="p-4">
            <ErrorAlert message={errorMessage(t, sites.error)} />
          </div>
        )}
        {sites.isPending && (
          <div className="grid gap-3 p-4">
            {[0, 1, 2].map((i) => (
              <Skeleton key={i} className="h-10 w-full" />
            ))}
          </div>
        )}
        {sites.isSuccess && total === 0 && (
          <div className="grid place-items-center gap-3 px-6 py-16 text-center">
            <Globe aria-hidden="true" className="text-muted-foreground size-8" />
            <p className="font-medium">{t('sites.emptyTitle')}</p>
            <p className="text-muted-foreground max-w-sm text-sm">{t('sites.empty')}</p>
            <Button onClick={() => open({ new: '1' })}>
              <Plus aria-hidden="true" />
              {t('sites.new')}
            </Button>
          </div>
        )}
        {sites.isSuccess && total > 0 && list.length === 0 && <p className="text-muted-foreground p-6 text-center text-sm">{t('sites.noMatch')}</p>}

        {list.length > 0 && (
          <>
            <Table className="hidden lg:table">
              <TableHeader>
                <TableRow>
                  <TableHead className="ps-4">{t('sites.col.name')}</TableHead>
                  <TableHead>{t('sites.col.domain')}</TableHead>
                  <TableHead>{t('sites.col.health')}</TableHead>
                  <TableHead>{t('sites.col.expires')}</TableHead>
                  <TableHead className="w-8" />
                </TableRow>
              </TableHeader>
              <TableBody>
                {visible.map((s) => {
                  const d = primary(s)
                  return (
                    <TableRow key={s.id} className="cursor-pointer" onClick={() => open({ site: s.id })}>
                      <TableCell className="max-w-64 ps-4">
                        <button
                          type="button"
                          className="flex max-w-full min-w-0 items-center gap-3 text-start font-medium outline-none focus-visible:underline"
                          onClick={(e) => {
                            e.stopPropagation()
                            open({ site: s.id })
                          }}
                        >
                          <SiteAvatar site={s} />
                          <span className="truncate" title={s.name}>
                            {s.name}
                          </span>
                        </button>
                      </TableCell>
                      <TableCell className="text-muted-foreground max-w-64 min-w-48">
                        <span className="block max-w-full truncate" title={d?.display}>
                          {d?.display}
                        </span>
                      </TableCell>
                      <TableCell className="max-w-64">
                        <HealthLine health={healthMap.get(s.id)} />
                      </TableCell>
                      <TableCell>
                        <Expires site={s} />
                      </TableCell>
                      <TableCell className="pe-4">
                        <ChevronRight aria-hidden="true" className="text-muted-foreground/70 size-4" />
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
            <ul className="divide-y lg:hidden">
              {visible.map((s) => {
                const d = primary(s)
                return (
                  <li key={s.id}>
                    <button
                      type="button"
                      onClick={() => open({ site: s.id })}
                      className="hover:bg-muted/40 focus-visible:bg-muted/40 flex w-full items-center gap-3 p-3 text-start outline-none"
                    >
                      <SiteAvatar site={s} />
                      <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] gap-0.5">
                        <span className="flex min-w-0 items-baseline justify-between gap-3">
                          <span className="truncate font-medium">{s.name}</span>
                          <span className="shrink-0">
                            <Expires site={s} />
                          </span>
                        </span>
                        <span className="flex min-w-0 items-center justify-between gap-3">
                          <span className="text-muted-foreground min-w-0 truncate text-sm">{d?.display}</span>
                          <span className="min-w-0 shrink">
                            <HealthLine health={healthMap.get(s.id)} />
                          </span>
                        </span>
                      </span>
                      <ChevronRight aria-hidden="true" className="text-muted-foreground/70 size-4 shrink-0" />
                    </button>
                  </li>
                )
              })}
            </ul>
          </>
        )}
        {pageCount > 1 && (
          <nav aria-label={t('pager.label')} className="flex items-center justify-between gap-2 border-t p-3">
            <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" disabled={current <= 1} onClick={() => setPage(current - 1)}>
              <ChevronLeft aria-hidden="true" />
              {t('pager.previous')}
            </Button>
            <span role="status" className="text-muted-foreground text-xs tabular-nums">
              {t('sites.page', { page: current, pages: pageCount })}
            </span>
            <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" disabled={current >= pageCount} onClick={() => setPage(current + 1)}>
              {t('pager.next')}
              <ChevronRight aria-hidden="true" />
            </Button>
          </nav>
        )}
      </Card>
    </>
  )
}
