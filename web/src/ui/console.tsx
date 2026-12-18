import { useEffect, useRef } from 'react'
import { cn } from '@/lib/utils'

export type ConsoleLine = { key: string; tone?: 'ok' | 'warn' | 'bad' | 'dim'; text: string; aside?: string }

const tones = { ok: 'text-emerald-400', warn: 'text-amber-300', bad: 'text-red-400', dim: 'text-zinc-500' } as const

/** Lines of a running task as in a terminal. It follows the newest one unless one scrolled up to read. */
export function Console({ label, lines, className }: { label: string; lines: ConsoleLine[]; className?: string }) {
  const box = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  useEffect(() => {
    if (follow.current && box.current) box.current.scrollTop = box.current.scrollHeight
  })
  return (
    <div
      ref={box}
      role="log"
      aria-label={label}
      aria-live="off"
      tabIndex={0}
      onScroll={(e) => {
        const el = e.currentTarget
        follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24
      }}
      className={cn('focus-visible:ring-ring/50 h-80 overflow-y-auto overscroll-contain bg-zinc-950 p-3 font-mono text-xs leading-5 text-zinc-200 outline-none focus-visible:ring-[3px]', className)}
    >
      {lines.map((line) => (
        <div key={line.key} className={cn('flex flex-wrap gap-x-3', line.tone && tones[line.tone])}>
          <span className="min-w-0 flex-1 basis-44 break-all">{line.text}</span>
          {line.aside && <span className="shrink-0 tabular-nums">{line.aside}</span>}
        </div>
      ))}
    </div>
  )
}
