import { ApiError } from '@/api/client'
import type { CloudflareAccountProblem } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey, Translate } from '@/i18n/i18n'

export function permissionLabel(t: Translate, permission: string): string {
  const key = `cloudflare.permission.${permission}` as MessageKey
  const label = t(key)
  return label === key ? permission : label
}

// Codes whose catalog message has placeholders are never sent with parameters in raw code
// fields (warnings, account problems, last purge error), so give them a parameter-free text.
const codeFallbacks: Record<string, MessageKey> = {
  'cloudflare.token_inactive': 'cloudflare.code.token_inactive',
  'cloudflare.rate_limited': 'cloudflare.code.rate_limited',
  'cloudflare.missing_permission': 'cloudflare.code.missing_permission',
}

export function codeText(t: Translate, code: string): string {
  const fallback = codeFallbacks[code]
  if (fallback) return t(fallback)
  const key = `errors.${code}` as MessageKey
  const text = t(key)
  return text === key ? code : text
}

/** Translates an API error, turning Cloudflare permission keys into readable labels. */
export function cloudflareErrorText(t: Translate, err: unknown): string {
  if (err instanceof ApiError && err.code === 'cloudflare.missing_permission') {
    const permission = typeof err.params.permission === 'string' ? permissionLabel(t, err.params.permission) : ''
    return t('errors.cloudflare.missing_permission', { permission })
  }
  return errorMessage(t, err)
}

export function warningText(t: Translate, warning: string): string {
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

export function sslModeText(t: Translate, mode: string): string {
  const key = `cloudflare.sslMode.${mode}` as MessageKey
  const text = t(key)
  return text === key ? mode : text
}

export function accountProblemText(t: Translate, problem: CloudflareAccountProblem): string {
  const account = problem.account_label || `${t('cloudflare.unnamed')} (${problem.account_id})`
  return t('cloudflare.accountProblem', { account, error: codeText(t, problem.error) })
}
