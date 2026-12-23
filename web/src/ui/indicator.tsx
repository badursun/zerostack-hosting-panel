import { useState } from 'react'
import { Check, Minus, TriangleAlert, X } from 'lucide-react'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

export type IndicatorKind = 'ok' | 'warn' | 'bad' | 'off'

const look = {
  // Good is quiet (ADR-0026): a check in the text colour, no green box.
  ok: { Icon: Check, box: 'text-foreground', text: 'text-muted-foreground' },
  warn: { Icon: TriangleAlert, box: 'bg-[var(--status-warn)] text-white', text: 'text-[var(--status-warn-fg)]' },
  bad: { Icon: X, box: 'bg-[var(--status-bad)] text-white', text: 'text-[var(--status-bad-fg)]' },
  off: { Icon: Minus, box: 'bg-muted-foreground/25 text-foreground', text: 'text-muted-foreground' },
} as const

/** A small sign: its shape and colour say how it is, the tooltip says the rest. A click does what
 * `onClick` says, or else keeps the tooltip open, for screens without a pointer. */
export function Indicator({ kind, label, detail, onClick }: { kind: IndicatorKind; label: string; detail: string; onClick?: () => void }) {
  const [open, setOpen] = useState(false)
  const { Icon, box, text } = look[kind]
  return (
    <Tooltip open={open} onOpenChange={setOpen}>
      <TooltipTrigger asChild>
        <button
          type="button"
          data-kind={kind}
          aria-label={`${label}: ${detail}`}
          onClick={(e) => {
            if (onClick) return onClick()
            e.preventDefault() // the tooltip would close
            setOpen(true)
          }}
          className={cn('focus-visible:ring-ring/50 pointer-coarse:min-h-9 inline-flex items-center gap-1 text-xs font-medium outline-none focus-visible:ring-2', text)}
        >
          <span aria-hidden="true" className={cn('flex size-3.5 items-center justify-center', box)}>
            <Icon className="size-2.5" strokeWidth={3.5} />
          </span>
          {label}
        </button>
      </TooltipTrigger>
      <TooltipContent className="max-w-72">{detail}</TooltipContent>
    </Tooltip>
  )
}
