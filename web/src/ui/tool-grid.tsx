import { useId } from 'react'
import type { LucideIcon } from 'lucide-react'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

// The plain tool grid of ADR-0026: icons in the text colour, thin lines instead of boxes, a title
// and at most one live value per cell. What a tool does is a tooltip, never a second line.

export type CellValueKind = 'warn' | 'bad'

const valueTone: Record<CellValueKind, string> = {
  warn: 'font-medium text-[var(--status-warn-fg)] [--dot:var(--status-warn)]',
  bad: 'font-medium text-[var(--status-bad-fg)] [--dot:var(--status-bad)]',
}

/** Two columns on wide screens, one on narrow ones; cells are divided by hairlines. */
export function ToolGrid({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-2" aria-label={title}>
      <h3 className="text-muted-foreground text-sm font-medium">{title}</h3>
      <div className="grid grid-cols-[minmax(0,1fr)] border-t sm:grid-cols-[repeat(2,minmax(0,1fr))] sm:[&>*:nth-child(odd)]:border-e">{children}</div>
    </section>
  )
}

/** One tool: icon, title and an optional live value. The hint opens on hover and on keyboard
 * focus, and screen readers get it as the description of the button. */
export function ToolCell({
  icon: Icon,
  title,
  hint,
  value,
  valueKind,
  onClick,
}: {
  icon: LucideIcon
  title: string
  hint: string
  value?: string
  valueKind?: CellValueKind
  onClick: () => void
}) {
  const hintId = useId()
  return (
    <div className="border-b">
      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            onClick={onClick}
            aria-describedby={hintId}
            className="hover:bg-accent focus-visible:ring-ring/50 flex min-h-12 w-full items-center gap-3 px-3 py-2.5 text-start outline-none focus-visible:ring-[3px] pointer-coarse:min-h-14"
          >
            <Icon aria-hidden="true" className="text-muted-foreground size-[18px] shrink-0" />
            <span className="min-w-0 flex-1 truncate text-sm font-medium">{title}</span>
            {/* A space, so a screen reader reads the title and the value as two words. */}
            {value && ' '}
            {value && (
              <span className={cn('text-muted-foreground inline-flex max-w-[60%] min-w-0 items-center gap-1.5 text-[13px]', valueKind && valueTone[valueKind])}>
                {valueKind && <span aria-hidden="true" className="size-1.5 shrink-0 bg-[var(--dot)]" />}
                <span className="truncate">{value}</span>
              </span>
            )}
          </button>
        </TooltipTrigger>
        <TooltipContent side="top" align="start" className="max-w-72" aria-hidden="true">
          {hint}
        </TooltipContent>
      </Tooltip>
      <span id={hintId} hidden>
        {hint}
      </span>
    </div>
  )
}
