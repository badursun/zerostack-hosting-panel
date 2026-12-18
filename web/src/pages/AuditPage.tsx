import { Fragment, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'
import { ChevronRight } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useAudit, useSites } from '@/api/hooks'
import type { AuditEntry } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey, Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { auditActionLabel, readAuditFilters, writeAuditFilters, type AuditFiltersValue } from '@/lib/audit'
import { formatDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { ErrorAlert } from '@/ui/form'
import { PageHeader } from '@/ui/page'
import { AuditFilters } from './AuditFilters'

const PAGE_SIZE = 50

const detailLabels: Record<string, MessageKey> = {
  reason: 'audit.detail.reason',
  count: 'audit.detail.count',
  snapshot: 'audit.detail.snapshot',
  metadata: 'audit.detail.metadata',
  files: 'audit.detail.files',
  skipped: 'audit.detail.skipped',
  domain: 'audit.detail.domain',
  provider: 'audit.detail.provider',
  host: 'audit.detail.host',
  login: 'audit.detail.login',
  public_pages_language: 'audit.detail.public_pages_language',
  from: 'audit.detail.from',
  to: 'audit.detail.to',
  state: 'audit.detail.state',
  path: 'audit.detail.path',
  dir: 'audit.detail.dir',
  to_release: 'audit.detail.to_release',
  source: 'audit.detail.source',
  repo: 'audit.detail.repo',
  branch: 'audit.detail.branch',
  auto_deploy: 'audit.detail.auto_deploy',
  endpoint: 'audit.detail.endpoint',
  bucket: 'audit.detail.bucket',
  prefix: 'audit.detail.prefix',
  error: 'audit.detail.error',
}

function localisedValue(t: Translate, key: string, value: unknown): string {
  if (key === 'error' && typeof value === 'string') {
    const k = `errors.${value}` as MessageKey
    const msg = t(k)
    return msg === k ? value : msg
  }
  if (key === 'state' && typeof value === 'string') {
    const k = `site.state.${value}` as MessageKey
    const msg = t(k)
    return msg === k ? value : msg
  }
  if (key === 'source' && typeof value === 'string') {
    const k = `source.${value}` as MessageKey
    const msg = t(k)
    return msg === k ? value : msg
  }
  if (key === 'reason' && value === 'rate_limited') return t('audit.reason.rate_limited')
  if (typeof value === 'boolean') return value ? t('audit.value.yes') : t('audit.value.no')
  if (value === null || value === undefined) return ''
  if (typeof value === 'object') return JSON.stringify(value)
  return String(value)
}

function AuditDetails({ entry: e }: { entry: AuditEntry }) {
  const { t } = useI18n()
  const details = Object.entries(e.details ?? {}).filter(([key]) => key !== 'path')
  if (details.length === 0) return null
  return (
    <details className="group mt-1 text-xs">
      <summary className="text-muted-foreground hover:text-foreground inline-flex cursor-pointer items-center gap-1 list-none pointer-coarse:flex pointer-coarse:min-h-11">
        <ChevronRight aria-hidden="true" className="size-3 transition-transform group-open:rotate-90" />
        {t('audit.details')}
      </summary>
      <dl className="mt-1 grid gap-1 border p-2 sm:grid-cols-[auto_minmax(0,1fr)] sm:gap-x-3">
        <dt className="text-muted-foreground">{t('audit.actor')}</dt>
        <dd className="break-all">{e.actor}</dd>
        {e.target && (
          <>
            <dt className="text-muted-foreground">{t('audit.target')}</dt>
            <dd className="break-all">{e.target}</dd>
          </>
        )}
        {details.map(([key, value]) => (
          <Fragment key={key}>
            <dt className="text-muted-foreground">{detailLabels[key] ? t(detailLabels[key]) : key}</dt>
            <dd className="break-all">{localisedValue(t, key, value)}</dd>
          </Fragment>
        ))}
      </dl>
    </details>
  )
}

function useDebounced(value: string, ms: number): string {
  const [debounced, setDebounced] = useState(value)
  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), ms)
    return () => window.clearTimeout(timer)
  }, [value, ms])
  return debounced
}

/** The audit trail: filter by date, action, result or site, and load older entries by cursor. */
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
  const entries = useMemo(() => {
    const unique = new Map<number, AuditEntry>()
    for (const page of audit.data?.pages ?? []) for (const entry of page.entries ?? []) unique.set(entry.id, entry)
    return [...unique.values()]
  }, [audit.data])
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
      <Card className="gap-0 overflow-hidden py-0">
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
                      <li key={e.id} className="grid gap-1 px-3 py-2.5 text-sm sm:grid-cols-[11rem_minmax(0,1fr)_auto] sm:items-baseline sm:gap-3">
                        <span className="text-muted-foreground whitespace-nowrap">{formatDateTime(lang, e.at)}</span>
                        <span className="min-w-0">
                          <span className="font-medium">
                            {auditActionLabel(t, e.action)}
                            {target && <span className="text-muted-foreground ms-2 font-normal break-all">{target}</span>}
                            {path && <span className="text-muted-foreground ms-2 font-normal break-all">{path}</span>}
                          </span>
                          <AuditDetails entry={e} />
                        </span>
                        <span className={cn('text-xs', e.result === 'ok' ? 'text-muted-foreground' : 'text-destructive')}>
                          {t(e.result === 'ok' ? 'audit.result.ok' : e.result === 'denied' ? 'audit.result.denied' : 'audit.result.failed')} · {e.ip}
                        </span>
                      </li>
                    )
                  })}
              {audit.isSuccess && !audit.isFetching && entries.length === 0 && (
                <li className="text-muted-foreground p-6 text-center text-sm">
                  {t(audit.hasNextPage ? 'audit.searchMore' : active ? 'audit.noMatches' : 'audit.empty')}
                </li>
              )}
            </ul>
            {(audit.hasNextPage || (audit.isError && entries.length > 0)) && (
              <div className="grid gap-2 border-t p-3">
                {audit.isError && <ErrorAlert message={errorMessage(t, audit.error)} />}
                {audit.hasNextPage && (
                  <Button
                    variant="outline"
                    size="sm"
                    className="w-full sm:w-auto sm:justify-self-center"
                    disabled={audit.isFetchingNextPage || audit.isFetching || audit.isPlaceholderData}
                    onClick={() => void audit.fetchNextPage()}
                  >
                    {audit.isFetchingNextPage ? t('audit.loadingMore') : t('audit.loadMore')}
                  </Button>
                )}
              </div>
            )}
          </>
        )}
      </Card>
    </>
  )
}
