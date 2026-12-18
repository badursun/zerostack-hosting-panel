import type { CloudflareAttackStatus, CloudflareBotStatus } from '@/api/types'
import type { MessageKey, Translate } from '@/i18n/i18n'
import { cloudflareErrorText, codeText, permissionLabel } from './cloudflare'

/** How long a switch has been on, in the largest two useful units. */
export function formatElapsed(t: Translate, sinceMs: number, nowMs: number): string {
  const seconds = Math.max(0, Math.floor((nowMs - sinceMs) / 1000))
  const part = (key: MessageKey, count: number) => t(key, { count })
  if (seconds < 60) return part('cloudflare.duration.seconds', seconds)
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return part('cloudflare.duration.minutes', minutes)
  const hours = Math.floor(minutes / 60)
  if (hours < 24) {
    const rest = minutes % 60
    const head = part('cloudflare.duration.hours', hours)
    return rest > 0 ? `${head} ${part('cloudflare.duration.minutes', rest)}` : head
  }
  const days = Math.floor(hours / 24)
  const rest = hours % 24
  const head = part('cloudflare.duration.days', days)
  return rest > 0 ? `${head} ${part('cloudflare.duration.hours', rest)}` : head
}

export function securityLevelText(t: Translate, level: string): string {
  const key = `cloudflare.securityLevel.${level || 'unknown'}` as MessageKey
  const text = t(key)
  return text === key ? level || t('cloudflare.securityLevel.unknown') : text
}

export function botPlanText(t: Translate, plan: string): string {
  const key = `cloudflare.plan.${plan || 'unknown'}` as MessageKey
  const text = t(key)
  return text === key ? plan || t('cloudflare.plan.unknown') : text
}

export function botFieldText(t: Translate, field: string): string {
  const key = `cloudflare.bot.field.${field}` as MessageKey
  const text = t(key)
  return text === key ? field.replaceAll('_', ' ') : text
}

export function botValueText(t: Translate, value: unknown): string {
  if (typeof value === 'boolean') return t(value ? 'cloudflare.protection.on' : 'cloudflare.protection.off')
  if (typeof value === 'string') {
    const key = `cloudflare.bot.value.${value}` as MessageKey
    const text = t(key)
    return text === key ? value : text
  }
  if (typeof value === 'number') return String(value)
  return ''
}

export function protectionReasonText(t: Translate, reason: string, missingPermission = ''): string {
  if (reason === 'cloudflare.missing_permission' && missingPermission) {
    return t('errors.cloudflare.missing_permission', { permission: permissionLabel(t, missingPermission) })
  }
  if (!reason) return t('errors.cloudflare.api')
  return codeText(t, reason)
}

/** Domains of the attack zones whose proxy is explicitly off. */
export function attackUnproxiedDomains(attack: CloudflareAttackStatus): string[] {
  return attack.zones.flatMap((zone) => zone.domains.filter((domain) => domain.proxied === false).map((domain) => domain.domain))
}

export function attackHosts(attack: CloudflareAttackStatus, zones = attack.zones): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const zone of zones) {
    for (const domain of zone.domains) {
      if (!seen.has(domain.domain)) {
        seen.add(domain.domain)
        out.push(domain.domain)
      }
    }
  }
  return out
}

export function attackAvailableWithPermission(t: Translate, attack: CloudflareAttackStatus): string {
  return protectionReasonText(t, attack.reason, attack.missing_permission)
}

export function attackPermissionMissing(attack: CloudflareAttackStatus, optional: string[]): string {
  return attack.missing_permission || (optional.includes('config_edit') ? 'config_edit' : '')
}

export function botPermissionMissing(bot: CloudflareBotStatus, optional: string[]): string {
  return bot.missing_permission || (optional.includes('bot_edit') ? 'bot_edit' : '')
}

export function botUnavailableText(t: Translate, bot: CloudflareBotStatus): string {
  if (bot.reason === 'cloudflare.bot_unsupported') {
    return t('cloudflare.bot.unsupportedPlan', { plan: botPlanText(t, bot.plan) })
  }
  return protectionReasonText(t, bot.reason, bot.missing_permission)
}

export function botResultToast(
  t: Translate,
  result: { requested: boolean; enabled: boolean; changed: boolean; skipped: unknown[] },
): { text: string; tone: 'ok' | 'error' } {
  if (!result.changed) {
    return { text: t('cloudflare.bot.toastUnchanged'), tone: 'ok' }
  }
  let text: string
  let tone: 'ok' | 'error' = 'ok'
  if (result.requested && result.enabled) text = t('cloudflare.bot.toastOn')
  else if (result.requested) text = t('cloudflare.bot.toastStillOff')
  else if (!result.enabled) text = t('cloudflare.bot.toastOff')
  else {
    text = t('cloudflare.bot.toastStillOn')
    tone = 'error'
  }
  if (result.skipped.length > 0) text = `${text}\n${t('cloudflare.bot.toastSkipped')}`
  return { text, tone }
}

export { cloudflareErrorText }
