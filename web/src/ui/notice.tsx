import { CircleCheck, Info, OctagonAlert, TriangleAlert } from 'lucide-react'
import { cn } from '@/lib/utils'

const kinds = {
  info: { Icon: Info, box: 'border-primary/30 bg-primary/5', icon: 'text-primary' },
  ok: { Icon: CircleCheck, box: 'border-[var(--status-ok)]/40 bg-[color-mix(in_oklab,var(--status-ok)_8%,transparent)]', icon: 'text-[var(--status-ok-fg)]' },
  warn: { Icon: TriangleAlert, box: 'border-[var(--status-warn)]/50 bg-[color-mix(in_oklab,var(--status-warn)_10%,transparent)]', icon: 'text-[var(--status-warn-fg)]' },
  bad: { Icon: OctagonAlert, box: 'border-destructive/50 bg-destructive/5 text-destructive', icon: '' },
} as const

/** A boxed remark: blue to know, green for done well, yellow to look at, red for what stands in the
 * way. */
export function Notice({ kind = 'info', className, children }: { kind?: keyof typeof kinds; className?: string; children: React.ReactNode }) {
  const { Icon, box, icon } = kinds[kind]
  return (
    <div data-kind={kind} className={cn('flex gap-3 border p-3 text-sm', box, className)}>
      <Icon aria-hidden="true" className={cn('mt-0.5 size-4 shrink-0', icon)} />
      <div className="grid min-w-0 flex-1 gap-1 break-words">{children}</div>
    </div>
  )
}
