import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Bot, ShieldAlert } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { keys, useCloudflareAccounts, useCloudflareProtection } from '@/api/hooks'
import type { CloudflareAttackStatus, CloudflareBotStatus, CloudflareSiteStatus } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { attackPermissionMissing, botPermissionMissing } from '@/lib/cloudflare-protection'
import { Notice } from '@/ui/notice'
import { ToolRow } from '@/ui/tool'
import { TokenCheck } from '@/pages/CloudflareToken'
import { CloudflareAttackSheet } from './CloudflareAttack'
import { CloudflareBotSheet } from './CloudflareBot'

type ToolState = React.ComponentProps<typeof ToolRow>['state']
type Tool = 'attack' | 'bot'

function attackState(t: ReturnType<typeof useI18n>['t'], attack: CloudflareAttackStatus): ToolState {
  if (!attack.available) return { kind: 'muted', text: t('cloudflare.protection.unavailable') }
  if (attack.enabled) {
    if (attack.partial) return { kind: 'warn', text: t('cloudflare.attack.state.partial') }
    if (!attack.effective) return { kind: 'warn', text: t('cloudflare.attack.state.noProxy') }
    return { kind: 'bad', text: t('cloudflare.attack.state.on') }
  }
  const anyProxied = attack.zones.some((zone) => zone.domains.some((domain) => domain.proxied === true))
  if (attack.zones.length > 0 && !anyProxied) return { kind: 'warn', text: t('cloudflare.attack.state.noProxy') }
  return { kind: 'muted', text: t('cloudflare.attack.state.off') }
}

function botState(t: ReturnType<typeof useI18n>['t'], bot: CloudflareBotStatus): ToolState {
  if (!bot.available) {
    return {
      kind: 'muted',
      text: t(bot.reason === 'cloudflare.bot_unsupported' ? 'cloudflare.bot.state.unsupported' : 'cloudflare.bot.state.unavailable'),
    }
  }
  if (bot.enabled) {
    if (bot.enabled_externally) return { kind: 'warn', text: t('cloudflare.bot.state.external') }
    return { kind: 'ok', text: t('cloudflare.bot.state.on') }
  }
  return { kind: 'muted', text: t('cloudflare.bot.state.off') }
}

/** The two Cloudflare protection tools in the details sheet. Each opens its own sheet; a token
 * that lacks the permission sends the row to the token check instead. */
export function CloudflareProtectionTools({ siteId, status }: { siteId: string; status: CloudflareSiteStatus }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const protection = useCloudflareProtection(siteId)
  const accounts = useCloudflareAccounts()
  const [tool, setTool] = useState<Tool | null>(null)
  const [token, setToken] = useState<string | null>(null)

  if (protection.isPending) {
    return (
      <div aria-busy="true" className="grid gap-3">
        <Skeleton className="h-20 w-full" />
        <Skeleton className="h-20 w-full" />
      </div>
    )
  }
  if (protection.isError || !protection.data) {
    return (
      <Notice kind="bad">
        <p>{cloudflareErrorText(t, protection.error)}</p>
        <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => void protection.refetch()}>
          {t('common.retry')}
        </Button>
      </Notice>
    )
  }

  const data = protection.data
  const attackPermission = attackPermissionMissing(data.attack, data.optional_missing_permissions)
  const botPermission = botPermissionMissing(data.bot, data.optional_missing_permissions)
  const accountId =
    data.attack.zones.find((zone) => zone.account_id)?.account_id ||
    data.bot.account_id ||
    status.domains.find((domain) => domain.zone_found && domain.account_id)?.account_id ||
    accounts.data?.[0]?.id ||
    ''

  function openToken() {
    if (accountId) setToken(accountId)
  }
  function closeToken() {
    setToken(null)
    void qc.invalidateQueries({ queryKey: keys.cloudflareProtection(siteId) })
    void qc.invalidateQueries({ queryKey: keys.cloudflareSite(siteId) })
  }

  return (
    <>
      <div className="grid gap-3">
        <ToolRow
          icon={ShieldAlert}
          tint="amber"
          title={t('cloudflare.attack.title')}
          description={t('cloudflare.attack.desc')}
          state={attackPermission ? { kind: 'warn', text: t('cloudflare.protection.permission') } : attackState(t, data.attack)}
          onClick={() => {
            if (attackPermission) openToken()
            else setTool('attack')
          }}
        />
        <ToolRow
          icon={Bot}
          tint="violet"
          title={t('cloudflare.bot.title')}
          description={t('cloudflare.bot.desc')}
          state={botPermission ? { kind: 'warn', text: t('cloudflare.protection.permission') } : botState(t, data.bot)}
          onClick={() => {
            if (botPermission) openToken()
            else setTool('bot')
          }}
        />
      </div>
      <CloudflareAttackSheet
        siteId={siteId}
        attack={data.attack}
        open={tool === 'attack'}
        onClose={() => setTool(null)}
      />
      <CloudflareBotSheet siteId={siteId} bot={data.bot} open={tool === 'bot'} onClose={() => setTool(null)} />
      <StackableSheet
        open={!!token}
        onOpenChange={(next) => !next && closeToken()}
        title={t('cloudflare.check.title')}
        size="md"
      >
        {token && <TokenCheck accountId={token} onClose={closeToken} />}
      </StackableSheet>
    </>
  )
}
