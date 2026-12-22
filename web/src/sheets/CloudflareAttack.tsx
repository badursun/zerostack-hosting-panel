import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Globe, ShieldAlert, ShieldCheck, Timer } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { cloudflareApi, keys } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { CloudflareAttackStatus, CloudflareProtection } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import {
  attackHosts,
  attackUnproxiedDomains,
  formatElapsed,
  protectionReasonText,
  securityLevelText,
} from '@/lib/cloudflare-protection'
import { BeforeAfter } from '@/ui/before-after'
import { ConfirmDialog } from '@/ui/confirm'
import { Notice } from '@/ui/notice'
import { ToolIntro, ToolRunning } from '@/ui/tool'
import { useToast } from '@/ui/toast'

type ConfirmMode = 'enable' | 'complete' | 'disable'

function ZoneLevel({ zone, level, showZone }: { zone: string; level: string; showZone: boolean }) {
  return (
    <span className="grid gap-0.5">
      {showZone && <span className="text-muted-foreground text-[10px] font-normal">{zone}</span>}
      <span>{level}</span>
    </span>
  )
}

/** Under Attack mode for one site's hostnames only, through a Cloudflare Configuration Rule. */
export function CloudflareAttackSheet({
  siteId,
  attack,
  open,
  onClose,
}: {
  siteId: string
  attack: CloudflareAttackStatus
  open: boolean
  onClose: () => void
}) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [confirm, setConfirm] = useState<ConfirmMode | null>(null)
  const [now] = useState(() => Date.now())
  const apply = useMutation({
    mutationFn: (enabled: boolean) => cloudflareApi.setAttack(siteId, enabled),
    onSuccess: (next) => {
      putQueryData<CloudflareProtection>(qc, keys.cloudflareProtection(siteId), (old) => (old ? { ...old, attack: next } : old))
      if (next.enabled) {
        toast(next.partial ? t('cloudflare.attack.toastPartial') : t('cloudflare.attack.toastOn'), next.partial ? 'error' : 'ok')
      } else {
        toast(t('cloudflare.attack.toastOff'))
      }
    },
    onError: (err) => toast(cloudflareErrorText(t, err), 'error'),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.cloudflareProtection(siteId) }),
  })

  const zones = attack.zones ?? []
  const allHosts = attackHosts(attack)
  const unproxied = attackUnproxiedDomains(attack)
  const disabledZones = zones.filter((zone) => !zone.enabled)
  const enabledZones = zones.filter((zone) => zone.enabled)
  const partial = attack.enabled && attack.partial
  const duration = attack.enabled_at > 0 ? formatElapsed(t, attack.enabled_at, now) : ''
  const targetZones = confirm === 'complete' ? disabledZones : confirm === 'disable' ? enabledZones : zones
  const target = targetZones.length > 0 ? targetZones : zones
  const targetHosts = attackHosts(attack, target)
  const confirmHosts = targetHosts.length > 0 ? targetHosts : allHosts
  const showZone = target.length > 1
  const rows = target.map((zone) => {
    const fromLevel =
      confirm === 'disable' ? 'under_attack' : zone.zone_security_level || zone.old_security_level
    const toLevel =
      confirm === 'disable' ? zone.old_security_level || zone.zone_security_level : 'under_attack'
    return {
      key: zone.zone_id,
      from: <ZoneLevel zone={zone.zone_name} level={securityLevelText(t, fromLevel)} showZone={showZone} />,
      to: <ZoneLevel zone={zone.zone_name} level={securityLevelText(t, toLevel)} showZone={showZone} />,
    }
  })

  function close() {
    if (apply.isPending) return
    setConfirm(null)
    onClose()
  }

  const footer = apply.isPending ? undefined : attack.available ? (
    attack.enabled ? (
      attack.partial ? (
        <>
          <Button type="button" variant="outline" onClick={() => setConfirm('disable')}>
            {t('cloudflare.attack.turnOff')}
          </Button>
          <Button type="button" onClick={() => setConfirm('complete')}>
            {t('cloudflare.attack.complete')}
          </Button>
        </>
      ) : (
        <Button type="button" onClick={() => setConfirm('disable')}>
          {t('cloudflare.attack.turnOff')}
        </Button>
      )
    ) : (
      <Button type="button" onClick={() => setConfirm('enable')}>
        {t('cloudflare.attack.turnOn')}
      </Button>
    )
  ) : (
    <Button type="button" variant="outline" onClick={close}>
      {t('common.done')}
    </Button>
  )

  return (
    <StackableSheet
      open={open}
      onOpenChange={(next) => !next && close()}
      title={t('cloudflare.attack.title')}
      size="md"
      busy={apply.isPending}
      footer={footer}
    >
      {!attack.available ? (
        <Notice kind="bad">
          <p role="alert">{protectionReasonText(t, attack.reason, attack.missing_permission)}</p>
        </Notice>
      ) : apply.isPending ? (
        <ToolRunning title={t('cloudflare.attack.applying')} />
      ) : (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
          {attack.enabled ? (
            <ToolIntro
              icon={ShieldAlert}
              tint="amber"
              title={t(attack.partial ? 'cloudflare.attack.partialTitle' : 'cloudflare.attack.onTitle')}
              facts={[
                ...(duration ? [{ icon: Timer, text: t('cloudflare.attack.onFor', { duration }) }] : []),
                ...(allHosts.length > 0 ? [{ icon: Globe, text: t('cloudflare.attack.hosts', { hosts: allHosts.join(', ') }) }] : []),
              ]}
            />
          ) : (
            <ToolIntro
              icon={ShieldAlert}
              tint="amber"
              title={t('cloudflare.attack.introTitle')}
              facts={[
                { icon: Globe, text: t('cloudflare.attack.fact.zone') },
                { icon: ShieldCheck, text: t('cloudflare.attack.fact.oldLevel') },
                { icon: Timer, text: t('cloudflare.attack.fact.off') },
              ]}
            />
          )}
          {partial && disabledZones.length > 0 && (
            <Notice kind="warn">
              <p>{t('cloudflare.attack.partial', { zones: disabledZones.map((zone) => zone.zone_name).join(', ') })}</p>
            </Notice>
          )}
          {unproxied.length > 0 && (
            <Notice kind="warn">
              <p>{t('cloudflare.attack.proxyOff', { hosts: unproxied.join(', ') })}</p>
            </Notice>
          )}
          {attack.unmatched_domains.length > 0 && (
            <Notice kind="warn">
              <p>{t('cloudflare.attack.unmatched', { domains: attack.unmatched_domains.join(', ') })}</p>
            </Notice>
          )}
        </div>
      )}
      <ConfirmDialog
        open={!!confirm}
        onOpenChange={(next) => !next && setConfirm(null)}
        title={t(
          confirm === 'disable'
            ? 'cloudflare.attack.confirmOffTitle'
            : confirm === 'complete'
              ? 'cloudflare.attack.confirmCompleteTitle'
              : 'cloudflare.attack.confirmOnTitle',
        )}
        confirmLabel={t(
          confirm === 'disable'
            ? 'cloudflare.attack.confirmOff'
            : confirm === 'complete'
              ? 'cloudflare.attack.confirmComplete'
              : 'cloudflare.attack.confirmEnable',
        )}
        description={<p>{t('cloudflare.attack.confirmHosts', { hosts: confirmHosts.join(', ') })}</p>}
        onConfirm={async () => {
          const enabled = confirm !== 'disable'
          setConfirm(null)
          try {
            await apply.mutateAsync(enabled)
          } catch {
            // the mutation shows the reason as a toast
          }
        }}
      >
        <BeforeAfter
          label={t('cloudflare.attack.changes')}
          before={t('change.now')}
          after={t('change.after')}
          rows={rows}
        />
        {confirm === 'complete' && disabledZones.length > 0 && (
          <Notice kind="warn">
            <p>{t('cloudflare.attack.partial', { zones: disabledZones.map((zone) => zone.zone_name).join(', ') })}</p>
          </Notice>
        )}
        {confirm !== 'disable' && unproxied.length > 0 && (
          <Notice kind="warn">
            <p>{t('cloudflare.attack.proxyOff', { hosts: unproxied.join(', ') })}</p>
          </Notice>
        )}
        {confirm === 'disable' && duration && (
          <Notice kind="info">
            <p>{t('cloudflare.attack.onFor', { duration })}</p>
          </Notice>
        )}
      </ConfirmDialog>
    </StackableSheet>
  )
}
