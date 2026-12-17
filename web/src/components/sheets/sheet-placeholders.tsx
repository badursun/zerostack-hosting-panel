// Ported from the author's earlier stackable-sheet implementation (same author).
import { cn } from '@/lib/utils'

function Skeleton({ className }: { className: string }) {
  return <div className={cn('bg-muted rounded-md motion-safe:animate-pulse', className)} />
}

// What a sheet shows where its content will be. A wait too short to notice shows nothing of
// it: it fades in late.
export const late = 'animate-in fade-in-0 fill-mode-backwards delay-200 duration-200'

export function Placeholders() {
  return (
    <div className={cn('flex flex-col gap-6', late)} aria-hidden="true">
      <div className="flex flex-col gap-2">
        <Skeleton className="h-5 w-2/5" />
        <Skeleton className="h-4 w-3/4" />
      </div>
      {[0, 1, 2].map((i) => (
        <div key={i} className="flex flex-col gap-2">
          <Skeleton className="h-3.5 w-24" />
          <Skeleton className="h-9 w-full" />
        </div>
      ))}
      <Skeleton className="h-24 w-full" />
    </div>
  )
}
