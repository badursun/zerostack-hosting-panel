import { ArrowDown, ArrowRight, Cloud } from 'lucide-react'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'

type Side = React.ReactNode

/** What is and what will be, line by line: the old in red and struck through on the left, the new
 * in green on the right. `null` is nothing; a line whose sides are the same stays as it is. The same
 * picture wherever something is replaced. */
export function BeforeAfter({ label, before, after, rows }: { label: string; before: string; after: string; rows: { key: string; from: Side | null; to: Side | null; same?: boolean }[] }) {
  return (
    <div role="table" aria-label={label} className="border text-sm">
      <div role="row" className="bg-muted/50 text-muted-foreground hidden grid-cols-[minmax(0,1fr)_1.25rem_minmax(0,1fr)] gap-x-3 border-b px-3 py-1.5 text-xs sm:grid">
        <span role="columnheader">{before}</span>
        <span aria-hidden="true" />
        <span role="columnheader">{after}</span>
      </div>
      <div role="rowgroup" className="divide-y">
        {rows.map(({ key, from, to, same }) => (
          <div key={key} role="row" className="grid items-center gap-x-3 gap-y-1.5 px-3 py-2.5 sm:grid-cols-[minmax(0,1fr)_1.25rem_minmax(0,1fr)]">
            <Cell kind={same ? 'same' : 'old'} empty={from === null}>
              {from}
            </Cell>
            <span aria-hidden="true" className="text-muted-foreground">
              <ArrowRight className="hidden size-4 sm:block" />
              <ArrowDown className="ms-2 size-4 sm:hidden" />
            </span>
            <Cell kind={same ? 'same' : 'new'} empty={to === null}>
              {to}
            </Cell>
          </div>
        ))}
      </div>
    </div>
  )
}

function Cell({ kind, empty, children }: { kind: 'old' | 'new' | 'same'; empty: boolean; children: React.ReactNode }) {
  const { t } = useI18n()
  return (
    <div
      role="cell"
      data-kind={empty ? 'none' : kind}
      className={cn(
        'min-w-0 px-2 py-1.5 break-all',
        empty && 'text-muted-foreground border border-dashed text-xs',
        !empty && kind === 'old' && 'bg-[color-mix(in_oklab,var(--status-bad)_10%,transparent)] [&_[data-value]]:line-through',
        !empty && kind === 'new' && 'bg-[color-mix(in_oklab,var(--status-ok)_13%,transparent)] font-medium',
      )}
    >
      {empty ? t('change.none') : children}
    </div>
  )
}

/** A DNS record in one line: type, value, and whether it goes through Cloudflare (orange cloud). */
export function RecordValue({ type, content, proxied, ttl }: { type?: string; content: string; proxied?: boolean; ttl?: number }) {
  const { t } = useI18n()
  const cloud = proxied === undefined ? '' : t(proxied ? 'cloudflare.dns.proxied' : 'cloudflare.dns.dnsOnly')
  return (
    <span className="flex min-w-0 items-center gap-2">
      {type && <span className="text-muted-foreground w-12 shrink-0 font-mono text-xs">{type}</span>}
      <code data-value="" className="min-w-0 flex-1 font-mono text-xs break-all">
        {content}
      </code>
      {ttl !== undefined && ttl !== 1 && <span className="text-muted-foreground shrink-0 text-xs font-normal">{t('cloudflare.dns.ttl', { ttl })}</span>}
      {cloud && (
        <span title={cloud} className="shrink-0">
          <Cloud aria-hidden="true" className={cn('size-4', proxied ? 'fill-[#f6821f] text-[#f6821f]' : 'text-muted-foreground')} />
          <span className="sr-only">{cloud}</span>
        </span>
      )}
    </span>
  )
}
