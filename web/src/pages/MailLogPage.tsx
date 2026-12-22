import { keepPreviousData, useInfiniteQuery } from '@tanstack/react-query'
import { useSearchParams } from 'react-router'
import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { api } from '@/api/client'
import { useSites } from '@/api/hooks'
import type { MailLogPage as LogPage } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { useDebounced } from '@/lib/debounce'
import { formatDateTime } from '@/lib/format'
import { usePages } from '@/lib/pages'
import { cn } from '@/lib/utils'
import { DateRangePicker } from '@/ui/date-picker'
import { FilterBar, FilterField } from '@/ui/filter-bar'
import { ErrorAlert } from '@/ui/form'
import { brand, MailOutcomeStatus } from '@/ui/mail'
import { PageHeader } from '@/ui/page'
import { Pager } from '@/ui/pager'
import { Select } from '@/ui/select'

const outcomes = ['accepted', 'rejected', 'transient', 'timeout', 'sending'] as const
// `site` is reserved for the site sheet in the address bar, so the site filter is `site_id`.
const names = ['q', 'outcome', 'provider', 'site_id', 'from', 'to'] as const
type Name = (typeof names)[number]

/** Every attempt to send a reminder, filtered and one page at a time. The filters are in the URL. */
export function MailLogPage() {
  const { t, lang } = useI18n()
  const [params, setParams] = useSearchParams()
  const sites = useSites()
  const value = Object.fromEntries(names.map((n) => [n, params.get(n) ?? ''])) as Record<Name, string>
  const set = (name: Name, v: string) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (v.trim()) next.set(name, v)
        else next.delete(name)
        return next
      },
      { replace: true },
    )
  const setRange = (range: { from: string; to: string }) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        for (const [name, v] of [['from', range.from], ['to', range.to]] as const) {
          if (v.trim()) next.set(name, v)
          else next.delete(name)
        }
        return next
      },
      { replace: true },
    )
  const q = useDebounced(value.q.trim(), 250)
  const { outcome, provider, site_id: site, from, to } = value
  const query = new URLSearchParams(Object.entries({ q, outcome, provider, site, from, to }).filter(([, v]) => v)).toString()
  const log = useInfiniteQuery({
    queryKey: ['mail', 'log', query],
    queryFn: ({ pageParam }) => api<LogPage>('GET', `/api/mail/log?${new URLSearchParams([...new URLSearchParams(query), ['limit', '50'], ...(pageParam ? [['cursor', pageParam]] : [])])}`),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    placeholderData: keepPreviousData,
  })
  const pages = usePages(log, query)
  const entries = pages.page?.entries ?? []
  const count = names.filter((n) => value[n].trim()).length
  return (
    <>
      <PageHeader title={t('nav.mailLog')} description={t('mail.log.hint')} />
      <Card data-paged="" className="scroll-mt-20 gap-0 overflow-hidden py-0">
        <FilterBar
          id="mail-log"
          search={value.q}
          onSearch={(v) => set('q', v)}
          placeholder={t('mail.log.searchPlaceholder')}
          count={count}
          onReset={() =>
            setParams(
              (prev) => {
                const next = new URLSearchParams(prev)
                for (const n of names) next.delete(n)
                return next
              },
              { replace: true },
            )
          }
          className="lg:grid-cols-[minmax(9rem,1fr)_minmax(7rem,1fr)_minmax(9rem,1fr)_minmax(12rem,1fr)_auto]"
        >
          <FilterField id="mail-log-outcome" label={t('audit.result')}>
            <Select
              id="mail-log-outcome"
              className="w-full min-w-0"
              value={outcome}
              onChange={(next) => set('outcome', next)}
              options={[{ value: '', label: t('audit.resultAll') }, ...outcomes.map((o) => ({ value: o, label: t(`mail.outcome.${o}`) }))]}
            />
          </FilterField>
          <FilterField id="mail-log-provider" label={t('mail.log.service')}>
            <Select
              id="mail-log-provider"
              className="w-full min-w-0"
              value={provider}
              onChange={(next) => set('provider', next)}
              options={[
                { value: '', label: t('mail.log.serviceAll') },
                { value: 'smtp', label: brand.smtp },
                { value: 'resend', label: brand.resend },
              ]}
            />
          </FilterField>
          <FilterField id="mail-log-site" label={t('audit.site')}>
            <Select
              id="mail-log-site"
              className="w-full min-w-0"
              value={site}
              onChange={(next) => set('site_id', next)}
              options={[{ value: '', label: t('audit.siteAll') }, ...(sites.data ?? []).map((s) => ({ value: s.id, label: s.name }))]}
            />
          </FilterField>
          <FilterField id="mail-log-range" label={t('picker.dateRange')}>
            <DateRangePicker id="mail-log-range" className="w-full min-w-0" value={{ from, to }} onChange={setRange} />
          </FilterField>
        </FilterBar>
        {log.isError && (
          <div className="border-b p-3">
            <ErrorAlert message={errorMessage(t, log.error)} />
          </div>
        )}
        {log.isPending && (
          <div className="grid gap-3 p-3">
            <Skeleton className="h-8 w-full" />
            <Skeleton className="h-8 w-full" />
          </div>
        )}
        {log.isSuccess && entries.length === 0 && <p className="text-muted-foreground p-6 text-center text-sm">{t(count ? 'audit.noMatches' : 'mail.log.empty')}</p>}
        {entries.length > 0 && (
          <ul aria-label={t('nav.mailLog')} aria-busy={log.isFetching || undefined} className={cn('divide-y', log.isPlaceholderData && 'opacity-60')}>
            {entries.map((e) => (
              <li key={e.id} className="grid min-w-0 gap-1 px-3 py-2.5 text-sm sm:grid-cols-[11rem_minmax(0,1fr)_auto] sm:items-baseline sm:gap-3">
                <span className="text-muted-foreground whitespace-nowrap">{formatDateTime(lang, e.started_at)}</span>
                <span className="grid min-w-0 gap-0.5">
                  <span className="font-medium break-words">{e.subject}</span>
                  <span className="text-muted-foreground text-xs break-all">
                    {[e.recipient, brand[e.provider], e.site_name, e.attempt_no > 1 && t('mail.log.attempt', { count: e.attempt_no })].filter(Boolean).join(' · ')}
                  </span>
                  {e.error && <span className="text-destructive text-xs break-words">{e.error}</span>}
                </span>
                <span>
                  <MailOutcomeStatus outcome={e.outcome} />
                </span>
              </li>
            ))}
          </ul>
        )}
        <Pager pages={pages} />
      </Card>
    </>
  )
}
