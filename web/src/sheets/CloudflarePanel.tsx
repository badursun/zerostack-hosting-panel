import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Cloud, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cloudflareApi, keys } from '@/api/hooks'
import type { CloudflareDomainStatus, CloudflarePurgeResult, CloudflareSiteStatus } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { ErrorAlert, Section } from '@/ui/form'
import { Status } from '@/ui/status'

function permissionLabel(t: ReturnType<typeof useI18n>['t'], permission: string): string {
  const key = `cloudflare.permission.${permission}` as MessageKey
  const label = t(key)
  return label === key ? permission : label
}

function warningText(t: ReturnType<typeof useI18n>['t'], warning: string): string {
  if (warning.startsWith('missing_permission:')) {
    return t('cloudflare.warn.missing_permission', { permission: permissionLabel(t, warning.slice('missing_permission:'.length)) })
  }
  if (warning.startsWith('zone_error:')) {
    return t('cloudflare.warn.zone_error', { error: codeText(t, warning.slice('zone_error:'.length)) })
  }
  if (warning.startsWith('dns_error:')) {
    return t('cloudflare.warn.dns_error', { error: codeText(t, warning.slice('dns_error:'.length)) })
  }
  const key = `cloudflare.warn.${warning}` as MessageKey
  const text = t(key)
  return text === key ? warning : text
}

function codeText(t: ReturnType<typeof useI18n>['t'], code: string): string {
  const key = `errors.${code}` as MessageKey
  const text = t(key)
  return text === key ? code : text
}

function sslModeText(t: ReturnType<typeof useI18n>['t'], mode: string): string {
  const key = `cloudflare.sslMode.${mode}` as MessageKey
  const text = t(key)
  return text === key ? mode : text
}

function DomainStatus({ status }: { status: CloudflareDomainStatus }) {
  const { t } = useI18n()
  const proxy = status.proxied === true ? t('cloudflare.proxied') : status.proxied === false ? t('cloudflare.dnsOnly') : t('cloudflare.proxyUnknown')
  const zone = status.zone_name || status.zone_id || status.domain
  return (
    <div className="bg-muted/50 grid gap-1.5 px-3 py-2 text-xs">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
        <Cloud aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
        <span className="min-w-0 font-medium break-all">
          {status.account_label ? t('cloudflare.zoneAccount', { zone, account: status.account_label }) : t('cloudflare.zone', { zone })}
        </span>
      </div>
      <div className="text-muted-foreground flex flex-wrap gap-x-3 gap-y-1">
        <span>{proxy}</span>
        <span>{t('cloudflare.sslMode', { mode: sslModeText(t, status.ssl_mode) })}</span>
      </div>
      {status.warnings.map((warning) => (
        <span key={warning} className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
          {warningText(t, warning)}
        </span>
      ))}
    </div>
  )
}

/** Cloudflare status and cache purge for one site, shown at the bottom of the Domains sheet. */
export function CloudflareSitePanel({ siteId, status }: { siteId: string; status: CloudflareSiteStatus }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const [result, setResult] = useState<CloudflarePurgeResult | null>(null)
  const auto = useMutation({
    mutationFn: (value: boolean) => cloudflareApi.setAutoPurge(siteId, value),
    onSuccess: (data) => {
      qc.setQueryData<CloudflareSiteStatus>(keys.cloudflareSite(siteId), (old) => (old ? { ...old, auto_purge: data.auto_purge } : old))
    },
  })
  const purge = useMutation({
    mutationFn: () => cloudflareApi.purge(siteId),
    onSuccess: (data) => setResult(data),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.cloudflareSite(siteId) }),
  })
  const matched = status.domains.filter((d) => d.zone_found)
  return (
    <Section title={t('settings.nav.cloudflare')}>
      {status.missing_permissions.length > 0 && (
        <p className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
          {t('cloudflare.missingPermissions', {
            permissions: status.missing_permissions.map((p) => permissionLabel(t, p)).join(', '),
          })}
        </p>
      )}
      {status.account_problems.map((problem) => (
        <p key={`${problem.account_id}:${problem.error}`} className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
          {t('cloudflare.accountProblem', {
            account: problem.account_label || problem.account_id,
            error: codeText(t, problem.error),
          })}
        </p>
      ))}
      {matched.length === 0 && status.missing_permissions.length === 0 && status.account_problems.length === 0 && (
        <p className="text-muted-foreground text-xs">{t('cloudflare.noZones')}</p>
      )}
      {matched.map((domain) => (
        <DomainStatus key={domain.domain} status={domain} />
      ))}
      <div className="grid gap-3 border p-3">
        <label className="pointer-coarse:min-h-11 flex cursor-pointer items-start gap-3 text-sm pointer-coarse:items-center">
          <input
            type="checkbox"
            className="accent-primary size-5 shrink-0"
            checked={status.auto_purge}
            disabled={auto.isPending}
            onChange={(e) => auto.mutate(e.target.checked)}
          />
          <span>
            <span className="block font-medium">{t('cloudflare.autoPurge')}</span>
            <span className="text-muted-foreground block text-xs">{t('cloudflare.autoPurgeHint')}</span>
          </span>
        </label>
        {auto.isError && <ErrorAlert message={errorMessage(t, auto.error)} />}
        <div className="flex flex-wrap items-center gap-2 border-t pt-3">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={purge.isPending || auto.isPending}
            onClick={() => {
              setResult(null)
              purge.mutate()
            }}
          >
            <RefreshCw aria-hidden="true" className={purge.isPending ? 'animate-spin' : ''} />
            {purge.isPending ? t('cloudflare.purging') : t('cloudflare.purge')}
          </Button>
          <span className="text-muted-foreground text-xs">{t('cloudflare.purgeHint')}</span>
        </div>
        {purge.isError && <ErrorAlert message={errorMessage(t, purge.error)} />}
        {result && (
          <div role="status" className="grid gap-1 text-xs">
            {result.zones.map((zone) => (
              <span
                key={zone.zone_id}
                className={
                  zone.accepted
                    ? 'font-medium break-words text-[var(--status-ok-fg)]'
                    : 'text-destructive font-medium break-words'
                }
              >
                {zone.accepted
                  ? t('cloudflare.purgedZone', { zone: zone.zone_name, hosts: zone.hosts.join(', ') })
                  : t('cloudflare.purgeZoneFailed', { zone: zone.zone_name, error: codeText(t, zone.error ?? 'internal') })}
              </span>
            ))}
            {result.account_problems.map((problem) => (
              <span key={`${problem.account_id}:${problem.error}`} className="text-destructive font-medium break-words">
                {t('cloudflare.accountProblem', {
                  account: problem.account_label || problem.account_id,
                  error: codeText(t, problem.error),
                })}
              </span>
            ))}
            {result.unmatched.length > 0 && (
              <span className="text-muted-foreground break-words">{t('cloudflare.unmatched', { hosts: result.unmatched.join(', ') })}</span>
            )}
          </div>
        )}
        {status.last_purge && (
          <p className="text-muted-foreground flex flex-wrap items-center gap-1.5 text-xs">
            {t('cloudflare.lastPurge', { time: formatDateTime(lang, status.last_purge.at) })}
            <Status kind={status.last_purge.status === 'accepted' ? 'ok' : 'bad'}>
              {status.last_purge.status === 'accepted' ? t('cloudflare.purgeStatus.accepted') : t('cloudflare.purgeStatus.failed')}
            </Status>
            {status.last_purge.error && <span className="text-destructive break-words">{codeText(t, status.last_purge.error)}</span>}
          </p>
        )}
      </div>
    </Section>
  )
}
