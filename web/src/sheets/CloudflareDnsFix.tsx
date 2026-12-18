import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { ApiError } from '@/api/client'
import { cloudflareApi, keys } from '@/api/hooks'
import type { CloudflareDnsApplyResult, CloudflareDnsChange, CloudflareDnsPreview, CloudflareDnsRecord } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { ErrorAlert } from '@/ui/form'

type Phase = 'preview' | 'applying' | 'result'
type T = ReturnType<typeof useI18n>['t']

function apiCode(error: unknown): string {
  return error instanceof ApiError ? error.code : ''
}

function changeText(t: T, change: CloudflareDnsChange): string {
  if (change.op === 'create') {
    return t('cloudflare.dns.change.create', { type: change.type, name: change.name, content: change.new?.content ?? '' })
  }
  if (change.op === 'update') {
    return t('cloudflare.dns.change.update', {
      type: change.type,
      name: change.name,
      from: change.old?.content ?? '',
      to: change.new?.content ?? '',
    })
  }
  if (change.op === 'delete') {
    return t('cloudflare.dns.change.delete', { type: change.type, name: change.name, content: change.old?.content ?? '' })
  }
  return `${change.op} ${change.type} ${change.name}`
}

/** The records once the changes are made. A corrected record keeps its TTL and proxy setting, so
 * the list of wanted records alone would promise something else. */
function recordsAfter({ current, changes }: CloudflareDnsPreview): CloudflareDnsRecord[] {
  const kept = current.flatMap((record) => {
    const change = changes.find((c) => c.record_id !== undefined && c.record_id === record.id)
    if (!change) return [record]
    return change.op === 'update' && change.new ? [change.new] : []
  })
  return [...kept, ...changes.flatMap((c) => (c.op === 'create' && c.new ? [c.new] : []))]
}

function RecordList({ records }: { records: CloudflareDnsRecord[] }) {
  const { t } = useI18n()
  if (records.length === 0) {
    return <p className="text-muted-foreground border border-dashed p-3 text-xs">{t('cloudflare.dns.none')}</p>
  }
  return (
    <ul className="grid gap-2">
      {records.map((record, index) => (
        <li key={`${record.id ?? 'new'}:${record.type}:${record.name}:${record.content}:${index}`} className="bg-muted/50 grid gap-1 px-3 py-2 text-xs">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
            <span className="font-mono font-medium">{record.type}</span>
            <span className="min-w-0 break-all">{record.name}</span>
          </div>
          <code className="font-mono break-all">{record.content}</code>
          <span className="text-muted-foreground flex flex-wrap gap-x-3 gap-y-0.5">
            <span>{record.ttl === 1 ? t('cloudflare.dns.ttlAuto') : t('cloudflare.dns.ttl', { ttl: record.ttl })}</span>
            <span>{record.proxied ? t('cloudflare.dns.proxied') : t('cloudflare.dns.dnsOnly')}</span>
          </span>
        </li>
      ))}
    </ul>
  )
}

/** The records before and after, and each change in words. */
export function DnsPreview({ preview }: { preview: CloudflareDnsPreview }) {
  const { t } = useI18n()
  if (!preview.has_changes) {
    return (
      <div className="grid gap-3 text-sm">
        <p className="font-medium">{t('cloudflare.dns.noChanges')}</p>
        <div className="grid gap-2">
          <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('cloudflare.dns.current')}</h3>
          <RecordList records={preview.current} />
        </div>
      </div>
    )
  }
  return (
    <div className="grid gap-5">
      <div className="grid gap-3 sm:grid-cols-2">
        <div className="grid content-start gap-2">
          <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('cloudflare.dns.before')}</h3>
          <RecordList records={preview.current} />
        </div>
        <div className="grid content-start gap-2">
          <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('cloudflare.dns.after')}</h3>
          <RecordList records={recordsAfter(preview)} />
        </div>
      </div>
      <div className="grid gap-2">
        <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('cloudflare.dns.changes')}</h3>
        <ul className="grid gap-1.5 text-xs">
          {preview.changes.map((change, index) => (
            <li key={`${change.op}:${change.type}:${change.name}:${change.record_id ?? index}`} className="break-words">
              {changeText(t, change)}
            </li>
          ))}
        </ul>
      </div>
      <p className="text-muted-foreground text-xs">{t('cloudflare.dns.applyWarn')}</p>
    </div>
  )
}

/**
 * Fixes one domain's A/AAAA/CNAME records to the server's public addresses in Cloudflare. The
 * sheet shows the preview comparison first, applies only the confirmed token, and refreshes
 * the preview when Cloudflare reports that the records changed in the meantime.
 */
export function CloudflareDnsFix({
  open,
  onClose,
  siteId,
  domain,
  display,
  session = 0,
}: {
  open: boolean
  onClose: () => void
  siteId: string
  domain: string
  display?: string
  session?: number
}) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const preview = useQuery({
    queryKey: keys.cloudflareDns(siteId, domain, session),
    queryFn: () => cloudflareApi.dnsPreview(siteId, domain),
    enabled: open,
    staleTime: 0,
    gcTime: 0,
  })
  const [phase, setPhase] = useState<Phase>('preview')
  const [outcome, setOutcome] = useState<CloudflareDnsApplyResult | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [refreshed, setRefreshed] = useState(false)

  function recalcStatus() {
    void qc.invalidateQueries({ queryKey: keys.site(siteId) })
    void qc.invalidateQueries({ queryKey: keys.sites, exact: true })
    void qc.invalidateQueries({ queryKey: keys.cloudflareSite(siteId) })
  }

  function close() {
    if (phase === 'applying') return
    onClose()
  }

  function retryPreview() {
    setPhase('preview')
    setError(null)
    setOutcome(null)
    setRefreshed(false)
    void preview.refetch()
  }

  async function apply() {
    const data = preview.data
    if (!data || !data.has_changes || phase === 'applying' || preview.isFetching) return
    setPhase('applying')
    setError(null)
    setOutcome(null)
    setRefreshed(false)
    try {
      const result = await cloudflareApi.dnsApply(siteId, { domain: data.domain, confirm: data.confirm })
      setOutcome(result)
      setPhase('result')
      recalcStatus()
    } catch (err) {
      if (apiCode(err) === 'cloudflare.dns_changed') {
        setRefreshed(true)
        setPhase('preview')
        void preview.refetch()
      } else {
        setError(err)
        setPhase('result')
        recalcStatus()
      }
    }
  }

  const restoreFailed = apiCode(error) === 'cloudflare.dns_restore_failed'
  const oldRecords = preview.data
    ? (() => {
        const deleted = preview.data.changes.flatMap((change) => (change.op === 'delete' && change.old ? [change.old] : []))
        return deleted.length > 0 ? deleted : preview.data.current
      })()
    : []

  let footer: React.ReactNode
  if (phase === 'preview') {
    if (preview.isPending) {
      footer = undefined
    } else if (preview.isError) {
      footer = (
        <>
          <Button type="button" variant="ghost" onClick={close}>
            {t('common.done')}
          </Button>
          <Button type="button" variant="outline" onClick={() => void preview.refetch()}>
            {t('common.retry')}
          </Button>
        </>
      )
    } else if (preview.data?.has_changes) {
      footer = (
        <>
          <Button type="button" variant="ghost" disabled={preview.isFetching} onClick={close}>
            {t('common.cancel')}
          </Button>
          <Button type="button" disabled={preview.isFetching} onClick={() => void apply()}>
            {preview.isFetching && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
            {preview.isFetching ? t('cloudflare.dns.refreshing') : t('cloudflare.dns.apply')}
          </Button>
        </>
      )
    } else {
      footer = (
        <Button type="button" onClick={close}>
          {t('common.done')}
        </Button>
      )
    }
  } else if (phase === 'result') {
    footer = error ? (
      <>
        <Button type="button" variant="ghost" onClick={close}>
          {t('common.done')}
        </Button>
        {!restoreFailed && (
          <Button type="button" variant="outline" onClick={retryPreview}>
            {t('common.retry')}
          </Button>
        )}
      </>
    ) : (
      <Button type="button" onClick={close}>
        {t('common.done')}
      </Button>
    )
  }

  const applyingBusy = phase === 'applying' || (phase === 'preview' && preview.isFetching && !preview.isPending)
  return (
    <StackableSheet
      open={open}
      onOpenChange={(next) => !next && close()}
      title={t('cloudflare.dns.title')}
      subtitle={display ?? domain}
      size="lg"
      loading={open && phase === 'preview' && preview.isPending}
      busy={applyingBusy}
      footer={footer}
    >
      {phase === 'preview' && refreshed && (
        <p role="alert" className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
          {t('cloudflare.dns.changedRefreshed')}
        </p>
      )}
      {phase === 'preview' && preview.isError && <ErrorAlert message={cloudflareErrorText(t, preview.error)} />}
      {phase === 'preview' && preview.data && !preview.isError && (
        <div className="grid gap-4">
          <p className="text-muted-foreground text-xs break-words">
            {preview.data.zone.account_label
              ? t('cloudflare.zoneAccount', { zone: preview.data.zone.name, account: preview.data.zone.account_label })
              : t('cloudflare.zone', { zone: preview.data.zone.name })}
          </p>
          <DnsPreview preview={preview.data} />
        </div>
      )}
      {phase === 'applying' && (
        <div role="status" className="grid justify-items-center gap-3 py-6 text-center text-sm">
          <RefreshCw aria-hidden="true" className="text-primary size-6 animate-spin motion-reduce:animate-none" />
          <p className="font-medium">{t('cloudflare.dns.applying')}</p>
          <p className="text-muted-foreground text-xs">{t('cloudflare.dns.applyingHint')}</p>
        </div>
      )}
      {phase === 'result' &&
        (error ? (
          <div className="grid gap-3">
            <ErrorAlert message={cloudflareErrorText(t, error)} />
            {restoreFailed && (
              <div className="border-destructive/50 bg-destructive/5 grid gap-2 border p-3 text-xs">
                <p className="text-destructive font-medium break-words">{t('cloudflare.dns.oldValues')}</p>
                <p className="text-muted-foreground">{t('cloudflare.dns.oldValuesHint')}</p>
                <RecordList records={oldRecords} />
              </div>
            )}
          </div>
        ) : outcome ? (
          <div role="status" className="grid gap-3 text-sm">
            <p className="font-medium">{outcome.changed ? t('cloudflare.dns.applied') : t('cloudflare.dns.noApplied')}</p>
            {outcome.changed && outcome.applied.length > 0 && (
              <div className="grid gap-2">
                <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('cloudflare.dns.changes')}</h3>
                <ul className="grid gap-1.5 text-xs">
                  {outcome.applied.map((change, index) => (
                    <li key={`${change.op}:${change.type}:${change.name}:${change.record_id ?? index}`} className="break-words">
                      {changeText(t, change)}
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {outcome.changed && <p className="text-muted-foreground text-xs">{t('cloudflare.dns.appliedHint')}</p>}
          </div>
        ) : null)}
    </StackableSheet>
  )
}
