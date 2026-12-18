import { Check } from 'lucide-react'
import { cn } from '@/lib/utils'

/** Horizontal step indicator. The labels are translated by the caller. */
export function Steps({ step, labels }: { step: number; labels: readonly string[] }) {
  return (
    <ol className="flex flex-wrap gap-x-5 gap-y-1 border-b pb-4 text-xs">
      {labels.map((label, index) => {
        const n = index + 1
        const current = n === step
        return (
          <li key={label} aria-current={current ? 'step' : undefined} className={cn('flex items-center gap-2', current ? 'font-medium' : 'text-muted-foreground')}>
            <span aria-hidden="true" className={cn('flex size-6 items-center justify-center', current ? 'bg-primary text-primary-foreground' : 'bg-muted')}>
              {n < step ? <Check className="size-3.5" /> : n}
            </span>
            {label}
          </li>
        )
      })}
    </ol>
  )
}
