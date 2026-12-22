import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Plus, RefreshCw, ShieldCheck, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { cloudflareApi, keys } from '@/api/hooks'
import type { CloudflareOriginCertificate, CloudflareSiteStatus } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText, codeText } from '@/lib/cloudflare'
import { formatTimestampDate } from '@/lib/format'
import { ErrorAlert } from '@/ui/form'

type Mode = 'create' | 'renew' | 'remove'
type Phase = 'confirm' | 'working' | 'result'
type Outcome = { ok: true; certificate?: CloudflareOriginCertificate } | { ok: false; error: unknown }

/**
 * Cloudflare origin certificate controls for one site, shown inside the Cloudflare block of the
 * Domains sheet. Creating, renewing and removing each open their own stepped sheet: what will
 * happen, progress, then the result. The certificate is only valid between Cloudflare and this
 * server, so every step states that plainly.
 */
export function CloudflareCertificate({ siteId, status }: { siteId: string; status: CloudflareSiteStatus }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const [open, setOpen] = useState(false)
  const [mode, setMode] = useState<Mode>('create')
  const [phase, setPhase] = useState<Phase>('confirm')
  const [outcome, setOutcome] = useState<Outcome | null>(null)
  if (!status.certificate_available) return null
  const certificate = status.certificate
  const proxied = status.domains.filter((d) => d.zone_found && d.proxied === true).map((d) => d.domain)
  const allNotProxied = status.domains.length > 0 && !status.domains.some((d) => d.proxied === true || d.proxied === null)
  const canIssue = !allNotProxied
  const coverHosts = proxied.length > 0 ? proxied : (certificate?.hosts ?? [])

  function start(next: Mode) {
    setMode(next)
    setPhase('confirm')
    setOutcome(null)
    setOpen(true)
  }

  function close() {
    if (phase === 'working') return
    setOpen(false)
  }

  async function run() {
    if (phase !== 'confirm') return
    setPhase('working')
    try {
      if (mode === 'remove') {
        await cloudflareApi.removeCertificate(siteId)
        setOutcome({ ok: true })
      } else {
        const issued = await cloudflareApi.issueCertificate(siteId)
        setOutcome({ ok: true, certificate: issued })
      }
    } catch (error) {
      setOutcome({ ok: false, error })
    } finally {
      void qc.invalidateQueries({ queryKey: keys.cloudflareSite(siteId) })
      setPhase('result')
    }
  }

  const title =
    mode === 'create'
      ? t('cloudflare.certificate.createTitle')
      : mode === 'renew'
        ? t('cloudflare.certificate.renewTitle')
        : t('cloudflare.certificate.removeTitle')
  const workingText =
    mode === 'remove'
      ? t('cloudflare.certificate.removing')
      : mode === 'renew'
        ? t('cloudflare.certificate.renewing')
        : t('cloudflare.certificate.creating')

  let footer: React.ReactNode
  if (phase === 'confirm') {
    footer = (
      <>
        <Button type="button" variant="ghost" onClick={close}>
          {t('common.cancel')}
        </Button>
        <Button type="button" variant={mode === 'remove' ? 'destructive' : 'default'} disabled={mode !== 'remove' && !canIssue} onClick={() => void run()}>
          {mode === 'remove'
            ? t('cloudflare.certificate.removeConfirm')
            : mode === 'renew'
              ? t('cloudflare.certificate.renewConfirm')
              : t('cloudflare.certificate.createConfirm')}
        </Button>
      </>
    )
  } else if (phase === 'result') {
    footer = outcome?.ok ? (
      <Button type="button" onClick={close}>
        {t('common.done')}
      </Button>
    ) : (
      <>
        <Button type="button" variant="ghost" onClick={close}>
          {t('common.done')}
        </Button>
        <Button
          type="button"
          variant="outline"
          onClick={() => {
            setOutcome(null)
            setPhase('confirm')
          }}
        >
          {t('common.retry')}
        </Button>
      </>
    )
  }

  return (
    <>
      {certificate ? (
        <div className="grid gap-2 border p-3 text-sm">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="flex items-center gap-2 font-medium">
              <ShieldCheck aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
              {t('cloudflare.certificate.label')}
            </span>
            <div className="flex flex-wrap items-center gap-2">
              <Button type="button" variant="outline" size="sm" onClick={() => start('renew')}>
                <RefreshCw aria-hidden="true" />
                {t('cloudflare.certificate.renew')}
              </Button>
              <Button type="button" variant="outline" size="sm" onClick={() => start('remove')}>
                <Trash2 aria-hidden="true" />
                {t('cloudflare.certificate.remove')}
              </Button>
            </div>
          </div>
          <div className="text-muted-foreground flex flex-wrap gap-x-3 gap-y-1 text-xs">
            {certificate.hosts.length > 0 && (
              <span className="break-words">{t('cloudflare.certificate.covers', { hosts: certificate.hosts.join(', ') })}</span>
            )}
            <span>{t('cloudflare.certificate.expires', { date: formatTimestampDate(lang, certificate.expires_at) })}</span>
          </div>
          {certificate.uncovered.length > 0 && (
            <p className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
              {t('cloudflare.certificate.uncovered', { domains: certificate.uncovered.join(', ') })}
            </p>
          )}
          {certificate.renew_error && (
            <p className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
              {t('cloudflare.certificate.renewError', { error: codeText(t, certificate.renew_error) })}
            </p>
          )}
        </div>
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-2 border p-3 text-sm">
          <span className="grid min-w-0 gap-0.5">
            <span className="flex items-center gap-2 font-medium">
              <ShieldCheck aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
              {t('cloudflare.certificate.label')}
            </span>
            <span className="text-muted-foreground text-xs">{t('cloudflare.certificate.none')}</span>
          </span>
          <Button type="button" variant="outline" size="sm" onClick={() => start('create')}>
            <Plus aria-hidden="true" />
            {t('cloudflare.certificate.create')}
          </Button>
        </div>
      )}
      <StackableSheet open={open} onOpenChange={(next) => !next && close()} title={title} size="md" busy={phase === 'working'} footer={footer}>
        {phase === 'confirm' && (
          <div className="grid gap-4 text-sm">
            <p>
              {mode === 'remove'
                ? t('cloudflare.certificate.removeIntro')
                : mode === 'renew'
                  ? t('cloudflare.certificate.renewIntro')
                  : t('cloudflare.certificate.createIntro')}
            </p>
            {mode !== 'remove' &&
              (allNotProxied ? (
                <p className="text-xs font-medium break-words text-[var(--status-warn-fg)]">{t('cloudflare.certificate.noProxied')}</p>
              ) : coverHosts.length > 0 ? (
                <div className="bg-muted/50 grid gap-1 border p-3 text-xs">
                  <span className="font-medium">{t('cloudflare.certificate.willCover')}</span>
                  <span className="break-words">{coverHosts.join(', ')}</span>
                </div>
              ) : (
                <p className="text-muted-foreground text-xs">{t('cloudflare.certificate.autoCover')}</p>
              ))}
            <ul className="text-muted-foreground grid list-disc gap-1.5 ps-5 text-xs">
              <li>{t('cloudflare.certificate.onlyCloudflare')}</li>
              {mode === 'remove' && <li>{t('cloudflare.certificate.removeProxyGetsOwn')}</li>}
              {mode === 'renew' && <li>{t('cloudflare.certificate.renewKeepsCurrent')}</li>}
              <li>{t(mode === 'remove' ? 'cloudflare.certificate.removeStrict' : 'cloudflare.certificate.sslModeManual')}</li>
            </ul>
          </div>
        )}
        {phase === 'working' && (
          <div role="status" className="grid justify-items-center gap-3 py-6 text-center text-sm">
            <RefreshCw aria-hidden="true" className="text-primary size-6 animate-spin motion-reduce:animate-none" />
            <p className="font-medium">{workingText}</p>
            <p className="text-muted-foreground text-xs">{t('cloudflare.certificate.workingHint')}</p>
          </div>
        )}
        {phase === 'result' &&
          outcome &&
          (outcome.ok ? (
            mode === 'remove' ? (
              <div role="status" className="grid gap-2 text-sm">
                <p className="flex items-center gap-2 font-medium">
                  <ShieldCheck aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
                  {t('cloudflare.certificate.removedTitle')}
                </p>
                <p className="text-muted-foreground text-xs">{t('cloudflare.certificate.removed')}</p>
              </div>
            ) : outcome.certificate ? (
              <div role="status" className="grid gap-3 text-sm">
                <p className="flex items-center gap-2 font-medium">
                  <ShieldCheck aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
                  {t(mode === 'renew' ? 'cloudflare.certificate.renewed' : 'cloudflare.certificate.created')}
                </p>
                <div className="bg-muted/50 grid gap-1 border p-3 text-xs">
                  {outcome.certificate.hosts.length > 0 && (
                    <span className="break-words">{t('cloudflare.certificate.covers', { hosts: outcome.certificate.hosts.join(', ') })}</span>
                  )}
                  <span>{t('cloudflare.certificate.expires', { date: formatTimestampDate(lang, outcome.certificate.expires_at) })}</span>
                  {outcome.certificate.uncovered.length > 0 && (
                    <span className="font-medium break-words text-[var(--status-warn-fg)]">
                      {t('cloudflare.certificate.uncovered', { domains: outcome.certificate.uncovered.join(', ') })}
                    </span>
                  )}
                </div>
                <p className="text-muted-foreground text-xs">{t('cloudflare.certificate.onlyCloudflare')}</p>
                <p className="text-muted-foreground text-xs">{t('cloudflare.certificate.sslModeManual')}</p>
              </div>
            ) : null
          ) : (
            <ErrorAlert message={cloudflareErrorText(t, outcome.error)} />
          ))}
      </StackableSheet>
    </>
  )
}
