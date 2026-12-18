import { ChevronRight, RefreshCw, type LucideIcon } from 'lucide-react'
import { cn } from '@/lib/utils'
import { Status } from './status'

// The parts a tool in its own sheet is made of: a row that opens it, a first page that says what it
// does, a page while it works, and big figures for the result.

const tints = {
  blue: 'bg-blue-500/10 text-blue-600 dark:text-blue-400',
  violet: 'bg-violet-500/10 text-violet-600 dark:text-violet-400',
  emerald: 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
  amber: 'bg-amber-500/12 text-amber-600 dark:text-amber-400',
} as const
export type Tint = keyof typeof tints

export function ToolRow({
  icon: Icon,
  tint,
  title,
  description,
  state,
  onClick,
}: {
  icon: LucideIcon
  tint: Tint
  title: string
  description: string
  state?: { kind: 'ok' | 'warn' | 'bad' | 'info' | 'muted'; text: string }
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="group hover:bg-accent/60 focus-visible:ring-ring/50 flex w-full items-center gap-4 border p-4 text-start outline-none focus-visible:ring-[3px]"
    >
      <span className={cn('flex size-12 shrink-0 items-center justify-center', tints[tint])}>
        <Icon aria-hidden="true" className="size-6" />
      </span>
      <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-1.5">
        <span className="grid min-w-0 flex-1 basis-44 gap-0.5">
          <span className="text-sm font-medium">{title}</span>
          <span className="text-muted-foreground text-xs">{description}</span>
        </span>
        {state && <Status kind={state.kind}>{state.text}</Status>}
      </span>
      <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 shrink-0 transition-transform group-hover:translate-x-0.5" />
    </button>
  )
}

/** The first page: what the tool does, and what one wants to know before starting it. */
export function ToolIntro({ icon: Icon, tint, title, facts }: { icon: LucideIcon; tint: Tint; title: string; facts: { icon: LucideIcon; text: string }[] }) {
  return (
    <div className="grid justify-items-center gap-5 py-6">
      <span className={cn('flex size-16 items-center justify-center', tints[tint])}>
        <Icon aria-hidden="true" className="size-8" />
      </span>
      <p className="max-w-md text-center text-base font-medium text-balance">{title}</p>
      <ul className="grid w-full max-w-md divide-y border">
        {facts.map(({ icon: Fact, text }) => (
          <li key={text} className="flex items-center gap-3 px-4 py-3 text-sm">
            <Fact aria-hidden="true" className="text-muted-foreground size-5 shrink-0" />
            {text}
          </li>
        ))}
      </ul>
    </div>
  )
}

export function ToolRunning({ title, hint }: { title: string; hint?: string }) {
  return (
    <div role="status" className="grid justify-items-center gap-3 py-16 text-center text-sm">
      <RefreshCw aria-hidden="true" className="text-primary size-8 animate-spin motion-reduce:animate-none" />
      <p className="font-medium">{title}</p>
      {hint && <p className="text-muted-foreground text-xs">{hint}</p>}
    </div>
  )
}

/** Two amounts as bars under each other, the second in proportion to the first. */
export function AmountBars({ before, after }: { before: { label: string; text: string; value: number }; after: { label: string; text: string; value: number } }) {
  const share = before.value > 0 ? Math.min(100, Math.max(1, (after.value / before.value) * 100)) : 100
  return (
    <dl className="grid gap-3 text-sm">
      {[
        { ...before, width: 100, color: 'text-muted-foreground/50' },
        { ...after, width: share, color: 'text-[var(--status-ok)]' },
      ].map(({ label, text, width, color }) => (
        <div key={label} className="grid gap-1">
          <div className="flex items-baseline justify-between gap-3">
            <dt className="text-muted-foreground text-xs">{label}</dt>
            <dd className="font-semibold tabular-nums">{text}</dd>
          </div>
          <svg aria-hidden="true" viewBox="0 0 100 4" preserveAspectRatio="none" className={cn('h-2.5 w-full', color)}>
            <rect width="100" height="4" className="text-muted fill-current" />
            <rect width={width} height="4" fill="currentColor" />
          </svg>
        </div>
      ))}
    </dl>
  )
}
