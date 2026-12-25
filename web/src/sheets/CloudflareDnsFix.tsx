import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { ApiError } from '@/api/client'
import { cloudflareApi, keys, siteApi } from '@/api/hooks'
import type { CloudflareDnsApplyResult, CloudflareDnsChange, CloudflareDnsPreview, CloudflareDnsRecord, Domain } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { formatElapsed } from '@/lib/cloudflare-protection'
import { dnsKind, recordPairs } from '@/lib/domain-state'
import { BeforeAfter, RecordValue } from '@/ui/before-after'
import { ErrorAlert } from '@/ui/form'
import { Indicator } from '@/ui/indicator'
import { domainDetail, domainStatus } from '@/ui/status'
import { invalidateSites, showSite } from './common'

type Phase = 'preview' | 'applying' | 'result'

function apiCode(error: unknown): string {
  return error instanceof ApiError ? error.code : ''
}

function RecordChanges({ changes, current }: { changes: CloudflareDnsChange[]; current?: CloudflareDnsRecord[] }) {
  const { t } = useI18n()
  const pairs = recordPairs(changes, current)
  // A domain and its www twin are fixed together: then each line says which name it is.
  const named = new Set(pairs.map((p) => p.name)).size > 1
  const value = (r: CloudflareDnsRecord | null) =>
    r && (
      <span className="grid min-w-0 gap-0.5">
        {named && <span className="text-muted-foreground text-xs break-all">{r.name}</span>}
        <RecordValue type={r.type} content={r.content} proxied={r.proxied} ttl={r.ttl} />
      </span>
    )
  return (
    <BeforeAfter
      label={t('cloudflare.dns.changes')}
      before={t('change.now')}
      after={t('change.after')}
      rows={pairs.map((pair) => ({ key: pair.key, from: value(pair.from), to: value(pair.to), same: pair.same }))}
    />
  )
}

function RecheckedStatus({ domain, sinceMs }: { domain: Domain; sinceMs?: number }) {
  const { t } = useI18n()
  const [now] = useState(() => Date.now())
  const status = domainStatus(domain)
  const detail =
    domain.dns_state === 'propagating' && sinceMs
      ? t('domain.detail.propagatingSince', { duration: formatElapsed(t, sinceMs, now) })
      : domainDetail(t, domain) || t(status.key)
  return (
    <div role="status" className="grid gap-1 text-xs">
      <div className="flex flex-wrap items-center gap-2">
        <Indicator kind={dnsKind(domain)} label={'DNS'} detail={detail} />
        <span className="font-medium">{t('cloudflare.dns.rechecked', { status: t(status.key) })}</span>
      </div>
      <span className="text-muted-foreground break-words">{detail}</span>
    </div>
  )
}

function RecordList({ records }: { records: CloudflareDnsRecord[] }) {
  return (
    <ul className="divide-y border">
      {records.map((r, i) => (
        <li key={r.id ?? i} className="px-3 py-2">
          <RecordValue type={r.type} content={r.content} proxied={r.proxied} ttl={r.ttl} />
        </li>
      ))}
    </ul>
  )
}

/** What each record is and what it becomes. */
export function DnsPreview({ preview }: { preview: CloudflareDnsPreview }) {
  const { t } = useI18n()
  if (!preview.has_changes)
    return (
      <div className="grid gap-3 text-sm">
        <p className="flex items-center gap-2 font-medium text-[var(--status-ok-fg)]">
          <Check aria-hidden="true" className="size-4 shrink-0" />
          {t('cloudflare.dns.noChanges')}
        </p>
        <RecordList records={preview.current} />
      </div>
    )
  return (
    <div className="grid gap-3">
      <RecordChanges changes={preview.changes} current={preview.current} />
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
  const recheck = useMutation({
    mutationFn: () => siteApi.checkDomains(siteId),
    onSuccess: (result) => {
      showSite(qc, result.site)
      void qc.invalidateQueries({ queryKey: keys.cloudflareSite(siteId) })
    },
  })
  const recheckNow = recheck.mutate
  const recheckedKey = useRef('')
  useEffect(() => {
    const data = preview.data
    if (!open || phase !== 'preview' || !data || data.has_changes) return
    const key = `${data.domain}|${data.confirm}`
    if (recheckedKey.current === key) return
    recheckedKey.current = key
    recheckNow()
  }, [open, phase, preview.data, recheckNow])
  const recheckedDomain =
    preview.data && recheck.data
      ? recheck.data.site.domains.find((d) => d.name.toLowerCase() === preview.data!.domain.toLowerCase())
      : undefined
  const recordUpdatedAt = Math.max(0, ...(preview.data?.current ?? []).map((r) => (r.modified_on ? Date.parse(r.modified_on) || 0 : 0)))

  function recalcStatus() {
    void qc.invalidateQueries({ queryKey: keys.site(siteId) })
    void invalidateSites(qc)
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
    recheckedKey.current = ''
    recheck.reset()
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
          {!preview.data.has_changes && (
            <div className="grid gap-2" aria-live="polite">
              {recheck.isPending && (
                <p role="status" className="text-xs text-muted-foreground">
                  {t('cloudflare.dns.rechecking')}
                </p>
              )}
              {recheck.isError && (
                <div className="grid gap-2">
                  <ErrorAlert message={errorMessage(t, recheck.error)} />
                  <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => recheckNow()}>
                    {t('common.retry')}
                  </Button>
                </div>
              )}
              {recheck.data && recheckedDomain && <RecheckedStatus domain={recheckedDomain} sinceMs={recordUpdatedAt || recheckedDomain.dns_propagating_since} />}
            </div>
          )}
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
              <RecordChanges changes={outcome.applied} />
            )}
            {outcome.changed && <p className="text-muted-foreground text-xs">{t('cloudflare.dns.appliedHint')}</p>}
          </div>
        ) : null)}
    </StackableSheet>
  )
}
