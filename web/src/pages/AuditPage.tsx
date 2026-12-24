import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useAudit, useSites } from '@/api/hooks'
import type { AuditEntry } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { auditActorLabel, auditEntryActionLabel, auditResultLabel, auditStateBefore, readAuditFilters, writeAuditFilters, type AuditFiltersValue } from '@/lib/audit'
import { useDebounced } from '@/lib/debounce'
import { formatDateTime } from '@/lib/format'
import { usePages } from '@/lib/pages'
import { cn } from '@/lib/utils'
import { AuditEntrySheet } from '@/sheets/AuditEntrySheet'
import { ErrorAlert } from '@/ui/form'
import { PageHeader } from '@/ui/page'
import { Pager } from '@/ui/pager'
import { AuditFilters } from './AuditFilters'

const PAGE_SIZE = 50

// One row of the table; on a narrow screen its cells fold into two lines.
const columns = 'lg:grid-cols-[11rem_minmax(6rem,3fr)_minmax(0,4fr)_minmax(0,5fr)_5rem_6rem]'

/** The audit trail: filter by date, action, result or site, one page at a time. */
export function AuditPage() {
  const { t, lang } = useI18n()
  const [params, setParams] = useSearchParams()
  const filters = readAuditFilters(params)
  const sites = useSites()
  const siteList = useMemo(() => (sites.data ?? []).map((s) => ({ id: s.id, name: s.name })), [sites.data])
  const siteNames = useMemo(() => new Map(siteList.map((s) => [s.id, s.name])), [siteList])
  // The search box is shared in the address bar at once; the query waits for a short pause.
  const q = useDebounced(filters.q.trim(), 250)
  const query = useMemo(
    () => ({
      q,
      action: filters.action,
      result: filters.result,
      site: filters.site,
      from: filters.from,
      to: filters.to,
      limit: PAGE_SIZE,
    }),
    [q, filters.action, filters.result, filters.site, filters.from, filters.to],
  )
  const audit = useAudit(query)
  const pages = usePages(audit, JSON.stringify(query))
  const entries = pages.page?.entries ?? []
  const stateBefore = auditStateBefore(entries)
  // The entry stays while its sheet slides out.
  const [shown, setShown] = useState<AuditEntry | null>(null)
  const [open, setOpen] = useState(false)
  const active =
    filters.action !== '' ||
    filters.result !== '' ||
    filters.site !== '' ||
    filters.from !== '' ||
    filters.to !== '' ||
    filters.q.trim() !== ''

  function changeFilters(next: AuditFiltersValue) {
    setParams((prev) => writeAuditFilters(new URLSearchParams(prev), next), { replace: true })
  }

  return (
    <>
      <PageHeader title={t('audit.title')} description={t('audit.subtitle')} />
      <Card data-paged="" className="scroll-mt-20 gap-0 overflow-hidden py-0">
        <AuditFilters value={filters} onChange={changeFilters} sites={siteList} />
        {audit.isError && entries.length === 0 && !audit.isFetchNextPageError && (
          <div className="grid gap-3 p-4">
            <ErrorAlert message={errorMessage(t, audit.error)} />
            <Button variant="outline" size="sm" className="w-fit" onClick={() => void audit.refetch()}>
              {t('common.retry')}
            </Button>
          </div>
        )}
        {!(audit.isError && entries.length === 0 && !audit.isFetchNextPageError) && (
          <>
            {audit.isFetching && !audit.isPending && !audit.isFetchingNextPage && entries.length > 0 && (
              <p className="text-muted-foreground border-b px-3 py-2 text-xs">{t('audit.loading')}</p>
            )}
            <div aria-hidden="true" className={cn('text-muted-foreground hidden gap-3 border-b px-3 py-2 text-xs lg:grid', columns)}>
              <span>{t('audit.time')}</span>
              <span>{t('audit.actor')}</span>
              <span>{t('audit.action')}</span>
              <span>{t('audit.target')}</span>
              <span>{t('audit.result')}</span>
            </div>
            <ul className="divide-y" aria-busy={audit.isFetching || undefined}>
              {audit.isPending && entries.length === 0
                ? [0, 1, 2].map((i) => (
                    <li key={i} className="px-3 py-3">
                      <Skeleton className="h-5 w-full" />
                    </li>
                  ))
                : entries.map((e) => {
                    const target = siteNames.get(e.target) ?? e.target
                    const path = typeof e.details?.path === 'string' ? e.details.path : ''
                    return (
                      <li key={e.id} className={cn('grid grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-x-3 px-3 py-1.5 text-sm', columns)}>
                        <span className="text-muted-foreground order-4 col-span-2 flex min-w-0 gap-x-2 text-xs lg:contents lg:text-sm">
                          <span className="shrink-0 whitespace-nowrap lg:order-1">{formatDateTime(lang, e.at)}</span>
                          <span className="max-w-[45%] shrink-0 truncate lg:order-2 lg:max-w-none">
                            {auditActorLabel(t, e.actor)}
                            {/* On a phone the target beside it already names the site. */}
                            {e.actor.startsWith('agent:') && siteNames.has(e.target) && <span className="max-lg:hidden"> · {siteNames.get(e.target)}</span>}
                          </span>
                          <span className="min-w-0 truncate lg:order-4">{[target, path].filter(Boolean).join(' · ')}</span>
                        </span>
                        <span className="order-1 min-w-0 truncate font-medium lg:order-3">{auditEntryActionLabel(t, e, stateBefore.get(e.id))}</span>
                        <span className={cn('order-2 text-xs lg:order-5', e.result === 'ok' ? 'text-muted-foreground' : 'text-destructive')}>{t(auditResultLabel(e.result))}</span>
                        <Button
                          variant="ghost"
                          size="sm"
                          className="order-3 row-span-2 lg:order-6 lg:justify-self-end lg:row-span-1"
                          onClick={() => {
                            setShown(e)
                            setOpen(true)
                          }}
                        >
                          {t('audit.details')}
                        </Button>
                      </li>
                    )
                  })}
              {audit.isSuccess && !audit.isFetching && entries.length === 0 && (
                <li className="text-muted-foreground p-6 text-center text-sm">
                  {t(pages.hasOlder ? 'audit.searchMore' : active ? 'audit.noMatches' : 'audit.empty')}
                </li>
              )}
            </ul>
            {audit.isFetchNextPageError && (
              <div className="border-t p-3">
                <ErrorAlert message={errorMessage(t, audit.error)} />
              </div>
            )}
            <Pager pages={pages} />
          </>
        )}
      </Card>
      {shown && <AuditEntrySheet open={open} onOpenChange={setOpen} entry={shown} action={auditEntryActionLabel(t, shown, stateBefore.get(shown.id))} siteName={siteNames.get(shown.target)} />}
    </>
  )
}
