import { ApiError } from '@/api/client'
import type { MessageKey, Translate } from './i18n'
import en from '@/locales/en.json'

/** Translates an API error code: `errors.<code>` when the catalog has it, a generic message otherwise. */
export function errorMessage(t: Translate, err: unknown): string {
  if (err instanceof ApiError) {
    const key = `errors.${err.code}`
    if (key in en) {
      // Plural forms are chosen by `count`; the rate-limit message counts seconds.
      return t(key as MessageKey, { count: Number(err.params.retry_after ?? 0), ...err.params })
    }
  }
  return t('errors.generic')
}

/** The suggestion the server offered for a refused domain, if any. */
export function domainSuggestion(err: unknown): string | null {
  return err instanceof ApiError && typeof err.params.suggestion === 'string' ? err.params.suggestion : null
}
