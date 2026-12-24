import { Check } from 'lucide-react'
import { cn } from '@/lib/utils'

/** Up to this many steps every name is written out on a wide screen; with more, only the current one. */
const writeAllUpTo = 5

/** The steps of one task, joined by a line that is filled up to the current one. The labels are
 * translated by the caller. */
export function Steps({ step, labels }: { step: number; labels: readonly string[] }) {
  return (
    <ol className="flex items-center border-b pb-4 text-xs">
      {labels.map((label, index) => {
        const n = index + 1
        const current = n === step
        const last = n === labels.length
        return (
          <li key={label} aria-current={current ? 'step' : undefined} className={cn('flex items-center', !current && 'min-w-0', !last && 'flex-1', current ? 'font-medium' : 'text-muted-foreground')}>
            <span
              aria-hidden="true"
              className={cn('flex size-7 shrink-0 items-center justify-center border', n <= step ? 'border-primary bg-primary text-primary-foreground' : 'bg-background', n < step && 'opacity-80')}
            >
              {n < step ? <Check className="size-3.5" /> : n}
            </span>
            {/* Many steps or a phone: only the current name is written out. */}
            <span className={cn('ms-2 min-w-0', current && 'whitespace-nowrap', !current && labels.length > writeAllUpTo && 'sr-only', !current && labels.length > 2 && 'max-sm:sr-only')}>{label}</span>
            {!last && <span aria-hidden="true" className={cn('mx-3 h-0.5 min-w-4 flex-1', labels.length > 3 && 'max-sm:mx-1.5 max-sm:min-w-2', n < step ? 'bg-primary' : 'bg-border')} />}
          </li>
        )
      })}
    </ol>
  )
}
