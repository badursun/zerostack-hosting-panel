import { ApiError } from '@/api/client'
import type { MessageKey, Translate } from './i18n'

const known: Record<string, MessageKey> = {
  'auth.invalid_credentials': 'errors.auth.invalid_credentials',
  'auth.rate_limited': 'errors.auth.rate_limited',
  'auth.weak_password': 'errors.auth.weak_password',
  'setup.invalid_token': 'errors.setup.invalid_token',
  'setup.invalid_username': 'errors.setup.invalid_username',
  'setup.already_done': 'errors.setup.already_done',
  'request.origin': 'errors.request.origin',
  network: 'errors.network',
}

/** Translates an API error code; unknown codes get a generic message. */
export function errorMessage(t: Translate, err: unknown): string {
  if (err instanceof ApiError) {
    const key = known[err.code]
    // Plural forms are chosen by `count`; the rate-limit message counts seconds.
    if (key) return t(key, { count: Number(err.params.retry_after ?? 0), ...err.params })
  }
  return t('errors.generic')
}
