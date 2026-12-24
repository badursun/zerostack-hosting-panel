import { useId } from 'react'
import { ChevronRight, type LucideIcon } from 'lucide-react'
import { cn } from '@/lib/utils'

// The plain tool grid of ADR-0026: icons in the text colour, thin lines instead of boxes, a title
// and at most one live value per cell. What a tool does is a tooltip, never a second line.

export type CellValueKind = 'warn' | 'bad'

const valueTone: Record<CellValueKind, string> = {
  warn: 'font-medium text-[var(--status-warn-fg)] [--dot:var(--status-warn)]',
  bad: 'font-medium text-[var(--status-bad-fg)] [--dot:var(--status-bad)]',
}

/** Two columns on wide screens, one on narrow ones; cells are divided by hairlines. An odd last
 * cell spans both columns, so no empty cell is left. */
export function ToolGrid({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-2" aria-label={title}>
      <h3 className="text-muted-foreground text-sm font-medium">{title}</h3>
      <div className="grid grid-cols-[minmax(0,1fr)] border-t sm:grid-cols-[repeat(2,minmax(0,1fr))] sm:[&>*:nth-child(odd)]:border-e sm:[&>*:nth-child(odd):last-child]:col-span-2 sm:[&>*:nth-child(odd):last-child]:border-e-0">{children}</div>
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
  // A plain CSS tooltip, not a Radix layer: it never takes a click meant for the cell beside it,
  // and Escape keeps closing the sheet even when focus came back to a cell and showed its hint.
  return (
    <div className="group/cell relative border-b">
      <button
        type="button"
        onClick={onClick}
        aria-describedby={hintId}
        className="hover:bg-accent/60 focus-visible:ring-ring/50 flex min-h-12 w-full items-center gap-3 px-3 py-2.5 text-start outline-none focus-visible:ring-[3px] focus-visible:ring-inset pointer-coarse:min-h-14"
      >
        <Icon aria-hidden="true" className="text-muted-foreground size-[18px] shrink-0" />
        {/* The title is never cut: it may wrap, the value gives way first. */}
        <span className="min-w-0 flex-1 text-sm font-medium break-words">{title}</span>
        {/* A space, so a screen reader reads the title and the value as two words. */}
        {value && ' '}
        {value && (
          <span className={cn('text-muted-foreground inline-flex max-w-[45%] min-w-0 shrink-0 items-center gap-1.5 text-[13px]', valueKind && valueTone[valueKind])}>
            {valueKind && <span aria-hidden="true" className="size-1.5 shrink-0 bg-[var(--dot)]" />}
            <span className="truncate">{value}</span>
          </span>
        )}
        <ChevronRight aria-hidden="true" className="text-muted-foreground/70 size-4 shrink-0" />
      </button>
      <span
        id={hintId}
        role="tooltip"
        className="bg-foreground text-background pointer-events-none invisible absolute start-10 bottom-[calc(100%-0.25rem)] z-20 w-max max-w-72 px-3 py-1.5 text-xs opacity-0 transition-opacity group-hover/cell:visible group-hover/cell:opacity-100 group-hover/cell:delay-300 group-has-[:focus-visible]/cell:visible group-has-[:focus-visible]/cell:opacity-100 pointer-coarse:hidden"
      >
        {hint}
      </span>
    </div>
  )
}
