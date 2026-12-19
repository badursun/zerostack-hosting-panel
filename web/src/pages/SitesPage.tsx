import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'
import { ChevronRight, Globe, Plus, Search } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useSites } from '@/api/hooks'
import type { Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDate } from '@/lib/format'
import { ErrorAlert } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { PageHeader } from '@/ui/page'
import { Select } from '@/ui/select'
import { DomainBadge, RenewalBadge, SiteAvatar, StateBadge } from '@/ui/status'

const filters = ['all', 'active', 'suspended', 'maintenance', 'due_soon', 'expired'] as const
type Filter = (typeof filters)[number]
type Sort = 'name' | 'expires' | 'created'

function primary(s: Site) {
  return s.domains.find((d) => d.primary) ?? s.domains[0]
}

export function SitesPage() {
  const { t, lang } = useI18n()
  const { open } = useSheetNav()
  const sites = useSites()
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

  const list = useMemo(() => {
    const q = query.trim().toLowerCase()
    const out = (sites.data ?? []).filter((s) => {
      if (q && !s.name.toLowerCase().includes(q) && !s.domains.some((d) => d.display.toLowerCase().includes(q) || d.name.includes(q)))
        return false
      if (filter === 'active' || filter === 'suspended' || filter === 'maintenance') return s.state === filter
      if (filter === 'due_soon' || filter === 'expired') return s.renewal === filter
      return true
    })
    return out.toSorted((a, b) =>
      sort === 'expires' ? a.expires_on.localeCompare(b.expires_on) : sort === 'created' ? b.created_at - a.created_at : a.name.localeCompare(b.name, lang),
    )
  }, [sites.data, query, filter, sort, lang])

  const total = sites.data?.length ?? 0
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
            <span className="bg-primary/10 text-primary flex size-12 items-center justify-center rounded-xl">
              <Globe aria-hidden="true" />
            </span>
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
            <Table className="hidden md:table">
              <TableHeader className="bg-muted/40">
                <TableRow>
                  <TableHead className="ps-4">{t('sites.col.name')}</TableHead>
                  <TableHead>{t('sites.col.domain')}</TableHead>
                  <TableHead>{t('sites.col.opens')}</TableHead>
                  <TableHead>{t('sites.col.expires')}</TableHead>
                  <TableHead>{t('sites.col.state')}</TableHead>
                  <TableHead>{t('sites.col.renewal')}</TableHead>
                  <TableHead className="w-8" />
                </TableRow>
              </TableHeader>
              <TableBody>
                {list.map((s) => {
                  const d = primary(s)
                  return (
                    <TableRow key={s.id} className="cursor-pointer" onClick={() => open({ site: s.id })}>
                      <TableCell className="ps-4">
                        <button
                          type="button"
                          className="flex items-center gap-3 text-start font-medium outline-none focus-visible:underline"
                          onClick={(e) => {
                            e.stopPropagation()
                            open({ site: s.id })
                          }}
                        >
                          <SiteAvatar site={s} />
                          {s.name}
                        </button>
                      </TableCell>
                      <TableCell>
                        <div className="grid justify-items-start gap-1">
                          <span className="truncate">{d?.display}</span>
                          {d && <DomainBadge domain={d} />}
                        </div>
                      </TableCell>
                      <TableCell className="text-muted-foreground">{formatDate(lang, s.opens_on)}</TableCell>
                      <TableCell>{formatDate(lang, s.expires_on)}</TableCell>
                      <TableCell>
                        <StateBadge state={s.state} />
                      </TableCell>
                      <TableCell>
                        <RenewalBadge site={s} />
                      </TableCell>
                      <TableCell className="pe-4">
                        <ChevronRight aria-hidden="true" className="text-muted-foreground size-4" />
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
            <ul className="divide-y md:hidden">
              {list.map((s) => {
                const d = primary(s)
                return (
                  <li key={s.id}>
                    <button
                      type="button"
                      onClick={() => open({ site: s.id })}
                      className="hover:bg-muted/40 focus-visible:bg-muted/40 flex w-full items-start gap-3 p-3 text-start outline-none"
                    >
                      <SiteAvatar site={s} />
                      <span className="grid min-w-0 flex-1 gap-1.5">
                        <span className="flex items-center justify-between gap-2">
                          <span className="truncate font-medium">{s.name}</span>
                          <StateBadge state={s.state} />
                        </span>
                        <span className="text-muted-foreground truncate text-sm">{d?.display}</span>
                        <span className="flex flex-wrap items-center gap-1.5">
                          {d && <DomainBadge domain={d} />}
                          <RenewalBadge site={s} />
                        </span>
                        <span className="text-muted-foreground text-xs">
                          {formatDate(lang, s.opens_on)} – {formatDate(lang, s.expires_on)}
                        </span>
                      </span>
                    </button>
                  </li>
                )
              })}
            </ul>
          </>
        )}
      </Card>
    </>
  )
}
