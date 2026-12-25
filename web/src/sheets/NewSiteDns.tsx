import { useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { cloudflareApi } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { ErrorAlert } from '@/ui/form'
import { DnsPreview } from './CloudflareDnsFix'

/** An approved DNS change: the fingerprint of what was shown. */
export type DnsApproval = { confirm: string; proxied: boolean }

/** The last question before a site is created: these records change at Cloudflare. Nothing is
 * changed here; the approval is used once the site exists. */
export function NewSiteDns({
  domain,
  www = false,
  open,
  onCancel,
  onContinue,
}: {
  domain: string
  /** The site also answers its www twin: its records change in the same step. */
  www?: boolean
  open: boolean
  onCancel: () => void
  onContinue: (approval: DnsApproval | null) => void
}) {
  const { t } = useI18n()
  const [proxied, setProxied] = useState(false)
  const preview = useQuery({
    queryKey: ['cloudflare', 'dns', 'new', domain, proxied, www],
    queryFn: () => cloudflareApi.dnsPreviewNew(domain, proxied, www),
    enabled: open,
    staleTime: 0,
    gcTime: 0,
    retry: false,
    placeholderData: keepPreviousData,
  })
  const p = preview.isError ? undefined : preview.data
  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && onCancel()}
      title={t('new.dnsConfirm')}
      subtitle={domain}
      size="lg"
      loading={open && preview.isPending}
      footer={
        <>
          <Button type="button" variant="ghost" onClick={onCancel}>
            {t('common.back')}
          </Button>
          {preview.isError ? (
            <>
              <Button type="button" variant="outline" onClick={() => void preview.refetch()}>
                {t('common.retry')}
              </Button>
              <Button type="button" onClick={() => onContinue(null)}>
                {t('new.dnsSkip')}
              </Button>
            </>
          ) : (
            <Button type="button" disabled={!p || preview.isFetching} onClick={() => p && onContinue(p.has_changes ? { confirm: p.confirm, proxied } : null)}>
              {t(p?.has_changes ? 'new.dnsApprove' : 'new.create')}
            </Button>
          )}
        </>
      }
    >
      {preview.isError && <ErrorAlert message={cloudflareErrorText(t, preview.error)} />}
      {p && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
          {p.has_changes && <p className="text-sm">{t('new.dnsConfirmHint')}</p>}
          <DnsPreview preview={p} />
          {/* Records that exist keep their setting. */}
          {p.current.length === 0 && (
            <label className="pointer-coarse:min-h-11 flex cursor-pointer items-start gap-3 border p-3 text-sm">
              <input type="checkbox" className="accent-primary size-5 shrink-0" checked={proxied} onChange={(e) => setProxied(e.target.checked)} />
              <span>
                {t('new.dnsProxied')}
                <span className="text-muted-foreground block text-xs">{t('new.dnsProxiedHint')}</span>
              </span>
            </label>
          )}
        </div>
      )}
    </StackableSheet>
  )
}
