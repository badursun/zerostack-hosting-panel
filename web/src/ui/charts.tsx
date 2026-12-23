import { useState } from 'react'
import { cn } from '@/lib/utils'

// Small charts with one series each, in neutral ink (ADR-0026: the accent colour is kept for the
// primary action). What a chart shows is also in the
// text beside it or in a table for screen readers.

/** The next round number above n: 1, 2 or 5 times a power of ten, so that the axis reads easily. */
export function niceMax(n: number): number {
  if (n <= 4) return 4
  const power = 10 ** Math.floor(Math.log10(n))
  return [1, 2, 4, 5, 10].map((f) => f * power).find((v) => v >= n)!
}

export type Bar = { label: string; value: number; text: string; tick?: string }

/** Amounts over time. Pointing at a column shows its time and amount. */
export function BarChart({ title, bars, format, headers }: { title: string; bars: Bar[]; format: (n: number) => string; headers: [string, string] }) {
  const [at, setAt] = useState<number | null>(null)
  const top = niceMax(Math.max(0, ...bars.map((b) => b.value)))
  const shown = at === null ? undefined : bars[at]
  return (
    <figure className="grid gap-1.5">
      <div aria-hidden="true" className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2">
        <div className="text-muted-foreground flex h-44 flex-col justify-between text-end text-xs leading-none tabular-nums">
          {[top, top / 2, 0].map((n) => (
            <span key={n}>{format(n)}</span>
          ))}
        </div>
        <div className="relative mt-1.5 h-[10.25rem]" onPointerLeave={() => setAt(null)}>
          {[0, 50, 100].map((y) => (
            <span key={y} className="absolute inset-x-0 border-t" style={{ top: `${y}%` }} />
          ))}
          <div className="absolute inset-0 flex">
            {bars.map((b, i) => (
              // The whole column reacts, not only the bar.
              <div key={i} data-bar="" className={cn('flex h-full min-w-0 flex-1 items-end justify-center px-px', at === i && 'bg-accent/60')} onPointerEnter={() => setAt(i)} onPointerDown={() => setAt(i)}>
                {b.value > 0 && <span className={cn('w-full max-w-6', at === i ? 'bg-foreground' : 'bg-muted-foreground')} style={{ height: `max(2px, ${(b.value / top) * 100}%)` }} />}
              </div>
            ))}
          </div>
          {shown && at !== null && (
            <div
              className={cn('bg-popover text-popover-foreground pointer-events-none absolute top-0 z-10 grid gap-0.5 border px-2.5 py-1.5 text-xs whitespace-nowrap shadow-md', at < bars.length / 2 ? 'translate-x-2' : '-translate-x-[calc(100%+0.5rem)]')}
              style={{ left: `${((at + (at < bars.length / 2 ? 1 : 0)) / bars.length) * 100}%` }}
            >
              <span className="text-muted-foreground">{shown.label}</span>
              <span className="font-semibold">{shown.text}</span>
            </div>
          )}
        </div>
        <span />
        <div className="text-muted-foreground flex pt-1.5 text-xs">
          {bars.map((b, i) => (
            <span key={i} className="relative h-4 min-w-0 flex-1">
              {b.tick && <span className="absolute start-1/2 -translate-x-1/2 whitespace-nowrap">{b.tick}</span>}
            </span>
          ))}
        </div>
      </div>
      <table className="sr-only">
        <caption>{title}</caption>
        <thead>
          <tr>
            <th>{headers[0]}</th>
            <th>{headers[1]}</th>
          </tr>
        </thead>
        <tbody>
          {bars.map((b, i) => (
            <tr key={i}>
              <td>{b.label}</td>
              <td>{b.text}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </figure>
  )
}

/** A share of 100 over time as a line; `null` leaves a gap. onPoint tells what is pointed at.
 * `summary` is the same series in words (lowest, highest, last) for screen readers. */
export function ShareLine({ values, onPoint, summary }: { values: (number | null)[]; onPoint: (index: number | null) => void; summary: string }) {
  const [at, setAt] = useState<number | null>(null)
  const point = (i: number | null) => {
    setAt(i)
    onPoint(i)
  }
  const last = Math.max(1, values.length - 1)
  const parts: string[] = []
  let part: string[] = []
  values.forEach((v, i) => {
    if (v !== null) part.push(`${(i / last) * 100},${100 - v}`)
    if ((v === null || i === values.length - 1) && part.length > 0) {
      parts.push(part.join(' '))
      part = []
    }
  })
  const index = (e: React.PointerEvent<SVGSVGElement>) => {
    const box = e.currentTarget.getBoundingClientRect()
    return Math.min(values.length - 1, Math.max(0, Math.round(((e.clientX - box.left) / box.width) * last)))
  }
  return (
    <>
      <svg aria-hidden="true" viewBox="0 0 100 100" preserveAspectRatio="none" className="h-10 w-full touch-pan-y border-b" onPointerMove={(e) => point(index(e))} onPointerDown={(e) => point(index(e))} onPointerLeave={() => point(null)}>
        {at !== null && <line x1={(at / last) * 100} x2={(at / last) * 100} y1="0" y2="100" className="stroke-muted-foreground" strokeWidth="1" vectorEffect="non-scaling-stroke" />}
        {parts.map((p, i) => (
          <polyline key={i} points={p} fill="none" className="stroke-foreground" strokeWidth="1.5" strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
        ))}
      </svg>
      <span className="sr-only">{summary}</span>
    </>
  )
}
