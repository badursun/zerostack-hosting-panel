import { Info, TriangleAlert } from 'lucide-react'
import { cn } from '@/lib/utils'

/** A boxed remark: blue for something to know, red for something that stands in the way. */
export function Notice({ kind = 'info', className, children }: { kind?: 'info' | 'bad'; className?: string; children: React.ReactNode }) {
  const Icon = kind === 'bad' ? TriangleAlert : Info
  return (
    <div className={cn('flex gap-3 border p-3 text-sm', kind === 'bad' ? 'border-destructive/50 bg-destructive/5 text-destructive' : 'border-primary/30 bg-primary/5', className)}>
      <Icon aria-hidden="true" className={cn('mt-0.5 size-4 shrink-0', kind === 'info' && 'text-primary')} />
      <div className="grid min-w-0 flex-1 gap-1 break-words">{children}</div>
    </div>
  )
}
