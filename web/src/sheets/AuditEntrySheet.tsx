import { Copy } from 'lucide-react'
import { StackableSheet } from '@/components/sheets'
import { Button } from '@/components/ui/button'
import type { AuditEntry } from '@/api/types'
import type { MessageKey, Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { auditActorLabel, auditResultLabel } from '@/lib/audit'
import { formatDateTime } from '@/lib/format'
import { useToast } from '@/ui/toast'

const detailLabels: Record<string, MessageKey> = {
  reason: 'audit.detail.reason',
  count: 'audit.detail.count',
  snapshot: 'audit.detail.snapshot',
  database_restored: 'audit.detail.database_restored',
  password: 'audit.detail.password',
  sessions: 'audit.detail.sessions',
  metadata: 'audit.detail.metadata',
  files: 'audit.detail.files',
  skipped: 'audit.detail.skipped',
  domain: 'audit.detail.domain',
  provider: 'audit.detail.provider',
  host: 'audit.detail.host',
  login: 'audit.detail.login',
  public_pages_language: 'audit.detail.public_pages_language',
  holding_template: 'audit.detail.holding_template',
  holding_use_default: 'audit.detail.holding_use_default',
  holding_logo: 'audit.detail.holding_logo',
  maintenance_until: 'audit.detail.maintenance_until',
  contact_details: 'audit.detail.contact_details',
  from: 'audit.detail.from',
  to: 'audit.detail.to',
  state: 'audit.detail.state',
  path: 'audit.detail.path',
  dir: 'audit.detail.dir',
  to_release: 'audit.detail.to_release',
  source: 'audit.detail.source',
  session: 'audit.detail.session',
  size: 'audit.detail.size',
  name: 'audit.detail.name',
  model: 'audit.detail.model',
  tool: 'audit.detail.tool',
  calls: 'audit.detail.calls',
  finish: 'audit.detail.finish',
  input_tokens: 'audit.detail.input_tokens',
  output_tokens: 'audit.detail.output_tokens',
  cache_read_tokens: 'audit.detail.cache_read_tokens',
  ms: 'audit.detail.ms',
  cost: 'audit.detail.cost',
  cost_source: 'audit.detail.cost_source',
  repo: 'audit.detail.repo',
  branch: 'audit.detail.branch',
  auto_deploy: 'audit.detail.auto_deploy',
  endpoint: 'audit.detail.endpoint',
  bucket: 'audit.detail.bucket',
  prefix: 'audit.detail.prefix',
  error: 'audit.detail.error',
  kind: 'audit.detail.kind',
  crashes: 'audit.detail.crashes',
  generation: 'audit.detail.generation',
}

function localisedValue(t: Translate, key: string, value: unknown): string {
  if (key === 'error' && typeof value === 'string') {
    const k = `errors.${value}` as MessageKey
    const msg = t(k)
    return msg === k ? value : msg
  }
  if (key === 'state' && typeof value === 'string') {
    const k = `site.state.${value}` as MessageKey
    const msg = t(k)
    return msg === k ? value : msg
  }
  if (key === 'source' && typeof value === 'string') {
    const k = `source.${value}` as MessageKey
    const msg = t(k)
    return msg === k ? value : msg
  }
  if (key === 'reason' && value === 'rate_limited') return t('audit.reason.rate_limited')
  if (typeof value === 'boolean') return value ? t('audit.value.yes') : t('audit.value.no')
  if (value === null || value === undefined) return ''
  if (Array.isArray(value)) return value.map((item) => (typeof item === 'object' ? JSON.stringify(item) : String(item))).join(', ')
  if (typeof value === 'object') return JSON.stringify(value)
  return String(value)
}

/** Values one may want to paste elsewhere: IDs, addresses, paths and long texts. */
const copyFrom = 20

type Row = { key: string; label: string; value: string; copy?: boolean }

/** Everything the audit log keeps about one entry, as a table of names and values. */
export function AuditEntrySheet({ open, onOpenChange, entry: e, action, siteName }: { open: boolean; onOpenChange: (open: boolean) => void; entry: AuditEntry; action: string; siteName?: string }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const actor = auditActorLabel(t, e.actor, siteName)
  const rows: Row[] = [
    { key: 'at', label: t('audit.time'), value: formatDateTime(lang, e.at), copy: false },
    { key: 'actor', label: t('audit.actor'), value: actor },
    { key: 'ip', label: t('audit.ip'), value: e.ip, copy: true },
    { key: 'result', label: t('audit.result'), value: t(auditResultLabel(e.result)) },
    { key: 'site', label: t('audit.site'), value: siteName ?? '' },
    { key: 'target', label: t('audit.target'), value: e.target, copy: true },
    { key: 'action', label: t('audit.actionName'), value: e.action, copy: true },
    { key: 'actorName', label: t('audit.actorName'), value: actor === e.actor ? '' : e.actor, copy: true },
    ...Object.entries(e.details ?? {}).map(([key, value]) => ({ key: `details.${key}`, label: detailLabels[key] ? t(detailLabels[key]) : key, value: localisedValue(t, key, value) })),
  ].filter((row) => row.value !== '')
  return (
    <StackableSheet open={open} onOpenChange={onOpenChange} title={action}>
      <dl className="divide-y border-y text-sm">
        {rows.map((row) => (
          <div key={row.key} className="grid min-h-10 grid-cols-[minmax(0,2fr)_minmax(0,3fr)_2rem] pointer-coarse:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_2.75rem] items-center gap-x-3 py-1">
            <dt className="text-muted-foreground break-words">{row.label}</dt>
            <dd className="py-1 whitespace-pre-wrap [overflow-wrap:anywhere]">{row.value}</dd>
            {(row.copy ?? row.value.length > copyFrom) && (
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={`${t('common.copy')}: ${row.label}`}
                onClick={() => void navigator.clipboard?.writeText(row.value).then(() => toast(t('common.copied')))}
              >
                <Copy aria-hidden="true" />
              </Button>
            )}
          </div>
        ))}
      </dl>
    </StackableSheet>
  )
}
