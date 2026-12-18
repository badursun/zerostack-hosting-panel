import type { MessageKey, Translate } from '@/i18n/i18n'

/** The readable label for an audit action code; an unknown code stays as it is. */
export function auditActionLabel(t: Translate, action: string): string {
  const key = `audit.action.${action}` as MessageKey
  const label = t(key)
  return label === key ? action : label
}

/** The actions the control handlers write, grouped for the filter menu. */
export const auditActionGroups: { label: MessageKey; actions: readonly string[] }[] = [
  { label: 'audit.filter.auth', actions: ['auth.login', 'auth.logout', 'auth.setup', 'auth.password_change', 'auth.sessions_revoked'] },
  {
    label: 'audit.filter.sites',
    actions: [
      'site.create',
      'site.update',
      'site.delete',
      'site.extend',
      'site.state',
      'site.replace_content',
      'site.redirects',
      'site.rollback',
      'site.preview',
      'site.source',
      'site.source_removed',
      'site.deploy_key',
      'site.webhook_secret',
      'site.git_deploy',
    ],
  },
  { label: 'audit.filter.files', actions: ['file.write', 'file.upload', 'file.mkdir', 'file.rename', 'file.delete'] },
  { label: 'audit.filter.domains', actions: ['domain.certificate'] },
  { label: 'audit.filter.git', actions: ['git.account_connected', 'git.account_removed'] },
  { label: 'audit.filter.settings', actions: ['settings.update'] },
  { label: 'audit.filter.backups', actions: ['backup.run', 'backup.restore', 'backup.storage', 'backup.storage_removed'] },
]

export const auditResults = ['', 'ok', 'failed', 'denied'] as const
export type AuditResultFilter = (typeof auditResults)[number]

export type AuditFiltersValue = {
  q: string
  action: string
  result: AuditResultFilter
  site: string
  from: string
  to: string
}

export const emptyAuditFilters: AuditFiltersValue = { q: '', action: '', result: '', site: '', from: '', to: '' }

/** How many filters are set, for the collapsed phone toggle and the clear button. */
export function activeAuditFilterCount(value: AuditFiltersValue): number {
  return [value.q.trim(), value.action, value.result, value.site, value.from, value.to].filter(Boolean).length
}

const filterKeys = ['q', 'action', 'result', 'site', 'from', 'to'] as const

/** Reads the filter form from the address bar. */
export function readAuditFilters(params: URLSearchParams): AuditFiltersValue {
  const result = params.get('result') ?? ''
  return {
    q: params.get('q') ?? '',
    action: params.get('action') ?? '',
    result: (auditResults as readonly string[]).includes(result) ? (result as AuditResultFilter) : '',
    site: params.get('site') ?? '',
    from: params.get('from') ?? '',
    to: params.get('to') ?? '',
  }
}

/** Writes only the filters that are set, so the address bar stays short. */
export function writeAuditFilters(params: URLSearchParams, value: AuditFiltersValue): URLSearchParams {
  const next = new URLSearchParams(params)
  for (const key of filterKeys) {
    const v = value[key].trim()
    if (v) next.set(key, v)
    else next.delete(key)
  }
  return next
}
