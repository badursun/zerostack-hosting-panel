import { useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Bot, Cloud, Globe, Info, ShieldCheck, Timer } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { ApiError } from '@/api/client'
import { cloudflareApi, keys } from '@/api/hooks'
import type { CloudflareBotPreview, CloudflareBotStatus } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import {
  botFieldText,
  botPlanText,
  botResultToast,
  botUnavailableText,
  botValueText,
  formatElapsed,
} from '@/lib/cloudflare-protection'
import { BeforeAfter } from '@/ui/before-after'
import { ConfirmDialog } from '@/ui/confirm'
import { Notice } from '@/ui/notice'
import { ToolIntro, ToolRunning } from '@/ui/tool'
import { useToast } from '@/ui/toast'

type Phase = 'idle' | 'previewing' | 'confirm' | 'applying'

/** Zone-wide bot protection (Bot Fight Mode / Super Bot Fight Mode), previewed and confirmed. */
export function CloudflareBotSheet({
  siteId,
  bot,
  open,
  onClose,
}: {
  siteId: string
  bot: CloudflareBotStatus
  open: boolean
  onClose: () => void
}) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [phase, setPhase] = useState<Phase>('idle')
  const [preview, setPreview] = useState<CloudflareBotPreview | null>(null)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const retryDesired = useRef<boolean | null>(null)
  const [now] = useState(() => Date.now())

  const duration = bot.enabled_at > 0 ? formatElapsed(t, bot.enabled_at, now) : ''

  function invalidate() {
    return qc.invalidateQueries({ queryKey: keys.cloudflareProtection(siteId) })
  }

  function close() {
    if (phase === 'previewing' || phase === 'applying') return
    setConfirmOpen(false)
    setPreview(null)
    setPhase('idle')
    onClose()
  }

  async function startAction(enabled: boolean) {
    retryDesired.current = null
    setPreview(null)
    setConfirmOpen(false)
    setPhase('previewing')
    try {
      const pv = await cloudflareApi.botPreview(siteId, enabled)
      setPreview(pv)
      setPhase('confirm')
      setConfirmOpen(true)
    } catch (err) {
      toast(cloudflareErrorText(t, err), 'error')
      setPhase('idle')
      void invalidate()
    }
  }

  function confirmChange(next: boolean) {
    setConfirmOpen(next)
    if (next) return
    const retry = retryDesired.current
    retryDesired.current = null
    setPreview(null)
    if (phase === 'confirm') setPhase('idle')
    if (retry !== null) setTimeout(() => void startAction(retry), 0)
  }

  async function applyConfirmed() {
    const pv = preview
    if (!pv) return
    setConfirmOpen(false)
    retryDesired.current = null
    setPhase('applying')
    try {
      const result = await cloudflareApi.botApply(siteId, { enabled: pv.enabled, confirm: pv.confirm })
      const notice = botResultToast(t, result)
      toast(notice.text, notice.tone)
      setPreview(null)
      await invalidate()
    } catch (err) {
      toast(cloudflareErrorText(t, err), 'error')
      if (err instanceof ApiError && err.code === 'cloudflare.protection_changed') {
        retryDesired.current = pv.enabled
      }
      setPreview(null)
      void invalidate()
    } finally {
      setPhase('idle')
    }
  }

  const busy = phase === 'previewing' || phase === 'applying'
  const footer =
    phase !== 'idle' ? undefined : !bot.available || bot.enabled_externally ? (
      <Button type="button" variant="outline" onClick={close}>
        {t('common.done')}
      </Button>
    ) : bot.enabled ? (
      <Button type="button" variant="outline" onClick={() => void startAction(false)}>
        {t('cloudflare.bot.turnOff')}
      </Button>
    ) : (
      <Button type="button" onClick={() => void startAction(true)}>
        {t('cloudflare.bot.turnOn')}
      </Button>
    )

  const sitesFact = { icon: Globe, text: t('cloudflare.bot.fact.sites', { count: bot.zone_sites.length }) }
  const zoneFact = { icon: Cloud, text: t('cloudflare.bot.fact.zone', { zone: bot.zone_name }) }

  return (
    <StackableSheet
      open={open}
      onOpenChange={(next) => !next && close()}
      title={t('cloudflare.bot.title')}
      size="md"
      busy={busy}
      footer={footer}
    >
      {!bot.available ? (
        <Notice kind="bad">
          <p role="alert">{botUnavailableText(t, bot)}</p>
        </Notice>
      ) : busy ? (
        <ToolRunning title={t(phase === 'previewing' ? 'cloudflare.bot.previewing' : 'cloudflare.bot.applying')} />
      ) : (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
          {bot.enabled_externally ? (
            <ToolIntro
              icon={Bot}
              tint="violet"
              title={t('cloudflare.bot.externalTitle')}
              facts={[zoneFact, sitesFact, { icon: Info, text: t('cloudflare.bot.externalFact') }]}
            />
          ) : bot.enabled ? (
            <ToolIntro
              icon={Bot}
              tint="violet"
              title={t('cloudflare.bot.onTitle')}
              facts={[
                ...(duration ? [{ icon: Timer, text: t('cloudflare.bot.onFor', { duration }) }] : []),
                zoneFact,
                sitesFact,
                { icon: ShieldCheck, text: t('cloudflare.bot.fact.restore') },
              ]}
            />
          ) : (
            <ToolIntro
              icon={Bot}
              tint="violet"
              title={t('cloudflare.bot.introTitle')}
              facts={[
                zoneFact,
                sitesFact,
                { icon: Info, text: t('cloudflare.bot.fact.plan', { plan: botPlanText(t, bot.plan) }) },
                { icon: ShieldCheck, text: t('cloudflare.bot.fact.restore') },
              ]}
            />
          )}
          {bot.panel_affected && (
            <Notice kind="warn">
              <p>{t('cloudflare.bot.panelAffected', { host: bot.panel_host })}</p>
            </Notice>
          )}
        </div>
      )}
      <ConfirmDialog
        open={confirmOpen && !!preview}
        onOpenChange={confirmChange}
        title={t(preview?.enabled ? 'cloudflare.bot.confirmOnTitle' : 'cloudflare.bot.confirmOffTitle')}
        confirmLabel={t(preview?.enabled ? 'cloudflare.bot.confirmOn' : 'cloudflare.bot.confirmOff')}
        description={
          preview && (
            <p>{t('cloudflare.bot.zonePlan', { zone: preview.zone_name, plan: botPlanText(t, preview.plan) })}</p>
          )
        }
        onConfirm={applyConfirmed}
      >
        {preview && (
          <>
            {preview.panel_affected && (
              <Notice kind="warn">
                <p>{t('cloudflare.bot.panelAffected', { host: preview.panel_host })}</p>
              </Notice>
            )}
            <section aria-label={t('cloudflare.bot.affectedSites')} className="grid gap-1.5">
              <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">
                {t('cloudflare.bot.affectedSites')}
              </h3>
              <ul className="divide-y border text-xs">
                {preview.zone_sites.map((site) => (
                  <li key={site.id} className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5 px-3 py-2">
                    <span className="font-medium">{site.name}</span>
                    <span className="text-muted-foreground min-w-0 break-all">{site.domains.join(', ')}</span>
                  </li>
                ))}
              </ul>
            </section>
            {preview.changes.length > 0 ? (
              <BeforeAfter
                label={t('cloudflare.bot.changes')}
                before={t('change.now')}
                after={t('change.after')}
                rows={preview.changes.map((change) => ({
                  key: change.field,
                  from: (
                    <span className="grid gap-0.5">
                      <span className="text-muted-foreground text-[10px] font-normal">{botFieldText(t, change.field)}</span>
                      <span>{botValueText(t, change.old)}</span>
                    </span>
                  ),
                  to: (
                    <span className="grid gap-0.5">
                      <span className="text-muted-foreground text-[10px] font-normal">{botFieldText(t, change.field)}</span>
                      <span>{botValueText(t, change.new)}</span>
                    </span>
                  ),
                }))}
              />
            ) : (
              <Notice kind="info">{t('cloudflare.bot.noChanges')}</Notice>
            )}
            {preview.skipped.length > 0 && (
              <Notice kind="warn">
                <p>{t('cloudflare.bot.skipped')}</p>
                <ul className="grid gap-0.5 text-xs">
                  {preview.skipped.map((item) => (
                    <li key={item.field}>
                      {t('cloudflare.bot.skippedLine', {
                        field: botFieldText(t, item.field),
                        value: botValueText(t, item.current),
                      })}
                    </li>
                  ))}
                </ul>
              </Notice>
            )}
          </>
        )}
      </ConfirmDialog>
    </StackableSheet>
  )
}
