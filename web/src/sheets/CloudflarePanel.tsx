import { useMutation, useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cloudflareApi, keys } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { CloudflareDomainStatus, CloudflareSiteStatus } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { accountProblemText, cloudflareErrorText, codeText, permissionLabel, sslModeText, warningText } from '@/lib/cloudflare'
import { formatDateTime } from '@/lib/format'
import { BrandIcon } from '@/ui/brand-icon'
import { ErrorAlert } from '@/ui/form'
import { Status } from '@/ui/status'
import { CloudflareCertificate } from './CloudflareCertificate'
import { CloudflareProtectionTools } from './CloudflareProtection'
import { useCloudflarePurge } from './useCloudflarePurge'

function DomainStatus({ status }: { status: CloudflareDomainStatus }) {
  const { t } = useI18n()
  const proxy = status.proxied === true ? t('cloudflare.proxied') : status.proxied === false ? t('cloudflare.dnsOnly') : t('cloudflare.proxyUnknown')
  const zone = status.zone_name || status.zone_id || status.domain
  return (
    <div className="bg-muted/50 grid gap-1.5 px-3 py-2 text-xs">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
        <BrandIcon name="cloudflare" />
        <span className="min-w-0 font-medium break-all">
          {status.account_label ? t('cloudflare.zoneAccount', { zone, account: status.account_label }) : t('cloudflare.zone', { zone })}
        </span>
      </div>
      <div className="text-muted-foreground flex flex-wrap gap-x-3 gap-y-1">
        <span>{proxy}</span>
        <span>{t('cloudflare.sslMode', { mode: sslModeText(t, status.ssl_mode) })}</span>
      </div>
      {status.warnings.map((warning) => (
        <span
          key={warning}
          className={
            warning === 'origin_cert_unproxied'
              ? 'text-destructive text-xs font-medium break-words'
              : 'text-xs font-medium break-words text-[var(--status-warn-fg)]'
          }
        >
          {warningText(t, warning)}
        </span>
      ))}
    </div>
  )
}

/** Cloudflare status and cache purge for one site, shown in its own sheet. */
export function CloudflareSitePanel({ siteId, status }: { siteId: string; status: CloudflareSiteStatus }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const auto = useMutation({
    mutationFn: (value: boolean) => cloudflareApi.setAutoPurge(siteId, value),
    onSuccess: (data) => {
      putQueryData<CloudflareSiteStatus>(qc, keys.cloudflareSite(siteId), (old) => (old ? { ...old, auto_purge: data.auto_purge } : old))
    },
  })
  const purge = useCloudflarePurge(siteId)
  const matched = status.domains.filter((d) => d.zone_found)
  const hasZones = matched.length > 0
  const showControls = hasZones || status.auto_purge || !!status.last_purge
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
      <CloudflareProtectionTools siteId={siteId} status={status} />
      {status.missing_permissions.length > 0 && (
        <p className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
          {t('cloudflare.missingPermissions', {
            permissions: status.missing_permissions.map((p) => permissionLabel(t, p)).join(', '),
          })}
        </p>
      )}
      {status.account_problems.map((problem) => (
        <p key={`${problem.account_id}:${problem.error}`} className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
          {accountProblemText(t, problem)}
        </p>
      ))}
      {matched.length === 0 && status.missing_permissions.length === 0 && status.account_problems.length === 0 && (
        <p className="text-muted-foreground text-xs">{t('cloudflare.noZones')}</p>
      )}
      {matched.map((domain) => (
        <DomainStatus key={domain.domain} status={domain} />
      ))}
      <CloudflareCertificate siteId={siteId} status={status} />
      {showControls && (
        <div className="grid gap-3 border-t pt-3">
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
          {auto.isError && <ErrorAlert message={cloudflareErrorText(t, auto.error)} />}
          {hasZones && (
            <div className="flex flex-wrap items-center gap-2 border-t pt-3">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={purge.isPending || auto.isPending}
                onClick={() => purge.mutate()}
              >
                <RefreshCw aria-hidden="true" className={purge.isPending ? 'animate-spin' : ''} />
                {purge.isPending ? t('cloudflare.purging') : t('cloudflare.purge')}
              </Button>
              <span className="text-muted-foreground text-xs">{t('cloudflare.purgeHint')}</span>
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
      )}
    </div>
  )
}
