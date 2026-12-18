import type { MessageKey, Translate } from '@/i18n/i18n'

/** The readable label for an audit action code; an unknown code stays as it is. */
export function auditActionLabel(t: Translate, action: string): string {
  const key = `audit.action.${action}` as MessageKey
  const label = t(key)
  return label === key ? action : label
}
