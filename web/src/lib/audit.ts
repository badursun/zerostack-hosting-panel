import type { MessageKey, Translate } from '@/i18n/i18n'

/** The readable label for an audit action code; an unknown code stays as it is. */
export function auditActionLabel(t: Translate, action: string): string {
  const key = `audit.action.${action}` as MessageKey
  const label = t(key)
  return label === key ? action : label
}

/** Who did it: the agent and MCP clients by name, everyone else as recorded. */
export function auditActorLabel(t: Translate, actor: string, siteName?: string): string {
  if (actor.startsWith('agent:')) return [t('agent.title'), siteName].filter(Boolean).join(' · ')
  if (actor.startsWith('mcp:')) return `MCP · ${actor.slice('mcp:'.length)}`
  return actor
}

/** The name of an entry's result. */
export function auditResultLabel(result: string): MessageKey {
  return result === 'ok' ? 'audit.result.ok' : result === 'denied' ? 'audit.result.denied' : 'audit.result.failed'
}

type AuditStateEntry = { id: number; action: string; target: string; result: string; details?: Record<string, unknown> }

/** The state a site was in before each successful state action on the loaded page, oldest first. */
export function auditStateBefore(entries: readonly AuditStateEntry[]): Map<number, string> {
  const last = new Map<string, string>()
  const before = new Map<number, string>()
  for (const entry of entries.toSorted((a, b) => a.id - b.id)) {
    if (entry.action !== 'site.state') continue
    const previous = last.get(entry.target)
    if (previous) before.set(entry.id, previous)
    const state = typeof entry.details?.state === 'string' ? entry.details.state : ''
    if (entry.result === 'ok' && state) last.set(entry.target, state)
  }
  return before
}

/** The action label for one entry; state changes use their real name (resume vs end maintenance). */
export function auditEntryActionLabel(t: Translate, entry: AuditStateEntry, stateBefore?: string): string {
  if (entry.action === 'site.state') {
    const state = typeof entry.details?.state === 'string' ? entry.details.state : ''
    if (state === 'suspended') return t('audit.action.site.state.suspended')
    if (state === 'maintenance') return t('audit.action.site.state.maintenance')
    if (state === 'active') {
      return stateBefore === 'maintenance' ? t('audit.action.site.state.maintenanceEnded') : t('audit.action.site.state.resumed')
    }
  }
  return auditActionLabel(t, entry.action)
}

/** The actions the control handlers write, grouped for the filter menu. The key is also the
 * bare group name the API accepts as an action filter. */
export const auditActionGroups: { key: string; label: MessageKey; actions: readonly string[] }[] = [
  { key: 'auth', label: 'audit.filter.auth', actions: ['auth.login', 'auth.logout', 'auth.setup', 'auth.password_change', 'auth.sessions_revoked', 'auth.2fa_setup', 'auth.2fa_enable', 'auth.2fa_disable', 'auth.2fa_recovery'] },
  {
    key: 'site',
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
      'site.git_webhook',
      'site.analyze',
      'site.optimize',
      'site.images',
      'site.loadtest',
    ],
  },
  { key: 'file', label: 'audit.filter.files', actions: ['file.write', 'file.upload', 'file.mkdir', 'file.rename', 'file.move', 'file.delete'] },
  { key: 'domain', label: 'audit.filter.domains', actions: ['domain.certificate'] },
  { key: 'git', label: 'audit.filter.git', actions: ['git.account_connected', 'git.account_removed'] },
  { key: 'settings', label: 'audit.filter.settings', actions: ['settings.update', 'health.check'] },
  { key: 'backup', label: 'audit.filter.backups', actions: ['backup.run', 'backup.restore', 'backup.storage', 'backup.storage_removed'] },
  { key: 'cloudflare', label: 'audit.filter.cloudflare', actions: ['cloudflare.account_connected', 'cloudflare.account_removed', 'cloudflare.settings', 'cloudflare.purge', 'cloudflare.dns_apply', 'cloudflare.certificate_issued', 'cloudflare.certificate_renewed', 'cloudflare.certificate_removed', 'cloudflare.attack', 'cloudflare.bot'] },
  { key: 'mail', label: 'audit.filter.mail', actions: ['mail.test'] },
  { key: 'update', label: 'audit.filter.update', actions: ['update.check', 'update.apply', 'update.settings'] },
  { key: 'audit', label: 'audit.filter.audit', actions: ['audit.archive_download'] },
  {
    key: 'mcp',
    label: 'audit.filter.mcp',
    actions: [
      'mcp.token_created',
      'mcp.token_revoked',
      'mcp.auth',
      'mcp:list_sites',
      'mcp:site_status',
      'mcp:list_files',
      'mcp:read_file',
      'mcp:search',
      'mcp:list_releases',
      'mcp:job_status',
      'mcp:site_report',
      'mcp.confirmation_confirmed',
      'mcp.confirmation_rejected',
      'mcp:redirects_get',
      'mcp:holding_get',
      'mcp:confirmation_status',
      'mcp:write_file',
      'mcp:delete_file',
      'mcp:rename_file',
      'mcp:make_dir',
      'mcp:replace_site_zip',
      'mcp:replace_site_url',
      'mcp:deploy_git',
      'mcp:redirects_set',
      'mcp:holding_set',
      'mcp:rollback',
      'mcp:purge_cache',
      'mcp:analyze',
      'mcp:optimize',
      'mcp:set_site_state',
    ],
  },
  {
    key: 'agent',
    label: 'audit.filter.agent',
    actions: [
      'agent.session_created',
      'agent.message',
      'agent.turn',
      'agent.stopped',
      'agent.model_changed',
      'agent.session_deleted',
      'agent.upload',
      'file.place_upload',
      'images.resize',
      'draft.create',
      'draft.preview',
      'draft.publish',
      'draft.discard',
      'agent.provider_added',
      'agent.provider_changed',
      'agent.provider_checked',
      'agent.provider_removed',
    ],
  },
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

// `site` is reserved for the site sheet in the address bar, so the site filter is `site_id`.
const filterKeys = { q: 'q', action: 'action', result: 'result', site: 'site_id', from: 'from', to: 'to' } as const

/** Reads the filter form from the address bar. */
export function readAuditFilters(params: URLSearchParams): AuditFiltersValue {
  const result = params.get('result') ?? ''
  return {
    q: params.get(filterKeys.q) ?? '',
    action: params.get(filterKeys.action) ?? '',
    result: (auditResults as readonly string[]).includes(result) ? (result as AuditResultFilter) : '',
    site: params.get(filterKeys.site) ?? '',
    from: params.get(filterKeys.from) ?? '',
    to: params.get(filterKeys.to) ?? '',
  }
}

/** Writes only the filters that are set, so the address bar stays short. */
export function writeAuditFilters(params: URLSearchParams, value: AuditFiltersValue): URLSearchParams {
  const next = new URLSearchParams(params)
  for (const [key, param] of Object.entries(filterKeys)) {
    // Spaces stay while typing ("a b"); the query itself is trimmed.
    const v = value[key as keyof AuditFiltersValue]
    if (v.trim()) next.set(param, v)
    else next.delete(param)
  }
  return next
}
