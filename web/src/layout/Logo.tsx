import { cn } from '@/lib/utils'

export function Logo({ className }: { className?: string }) {
  return (
    <div className={cn('bg-primary text-primary-foreground flex aspect-square size-8 items-center justify-center rounded-lg', className)}>
      <svg viewBox="0 0 24 24" className="size-4" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
        <path d="M6 6h12L6 18h12" />
      </svg>
    </div>
  )
}
