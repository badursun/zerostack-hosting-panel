import { useId, useState } from 'react'
import { ChevronDown, Search } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'

export type Choice = {
  id: string
  title: string
  picture?: string
  icon?: React.ReactNode
  aside: string
  /** Why it cannot be chosen. */
  blocked?: string
  /** The blocked text is a done state, not a problem: it stays in the muted colour (ADR-0026). */
  settled?: boolean
  details: string[]
}

type Ids = ReadonlySet<string>

const PAGE = 20

/** Things that will be changed, each of which can be left out. Long lists are searched and paged. */
export function ChoiceList({ title, items, left, onChange }: { title: string; items: Choice[]; left: Ids; onChange: (left: Ids) => void }) {
  const { t } = useI18n()
  const heading = useId()
  const [q, setQ] = useState('')
  const [page, setPage] = useState(0)
  const [opened, setOpened] = useState<string | null>(null)
  const open = items.filter((i) => !i.blocked)
  const chosen = open.filter((i) => !left.has(i.id)).length
  const found = items.filter((i) => i.title.toLowerCase().includes(q.trim().toLowerCase()))
  const pages = Math.max(1, Math.ceil(found.length / PAGE))
  const at = Math.min(page, pages - 1)

  function toggle(ids: string[], take: boolean) {
    const next = new Set(left)
    for (const id of ids) {
      if (take) next.delete(id)
      else next.add(id)
    }
    onChange(next)
  }
  return (
    <section aria-labelledby={heading} className="grid grid-cols-[minmax(0,1fr)] gap-2">
      <h3 id={heading} className="text-muted-foreground text-xs font-medium tracking-wide uppercase">
        {title}
      </h3>
      {items.length > 10 && (
        <div className="relative">
          <Search aria-hidden="true" className="text-muted-foreground absolute start-2.5 top-1/2 size-4 -translate-y-1/2" />
          <Input
            type="search"
            className="ps-8"
            aria-label={t('choice.search', { title })}
            placeholder={t('choice.placeholder')}
            autoCapitalize="none"
            spellCheck={false}
            value={q}
            onChange={(e) => {
              setQ(e.target.value)
              setPage(0)
            }}
          />
        </div>
      )}
      <div className="border text-sm">
        <label className="bg-muted/50 pointer-coarse:min-h-11 flex cursor-pointer items-center gap-3 border-b px-3 py-2 text-xs font-medium">
          <input
            type="checkbox"
            className="accent-primary size-5 shrink-0"
            disabled={open.length === 0}
            checked={open.length > 0 && chosen === open.length}
            ref={(el) => {
              if (el) el.indeterminate = chosen > 0 && chosen < open.length
            }}
            onChange={(e) => toggle(open.map((i) => i.id), e.target.checked)}
          />
          {t('choice.all')}
          <span className="text-muted-foreground ms-auto tabular-nums">{t('choice.count', { chosen, total: items.length })}</span>
        </label>
        <ul className="divide-y">
          {found.slice(at * PAGE, (at + 1) * PAGE).map((item) => {
            const taken = !item.blocked && !left.has(item.id)
            return (
              <li key={item.id}>
                <div className="flex items-center gap-3 px-3 py-2">
                  <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-3">
                    <input type="checkbox" className="accent-primary size-5 shrink-0" disabled={!!item.blocked} checked={taken} onChange={(e) => toggle([item.id], e.target.checked)} />
                    {item.picture ? <img src={item.picture} alt="" loading="lazy" decoding="async" className="bg-muted size-10 shrink-0 object-cover" /> : item.icon}
                    <span className={cn('grid min-w-0 flex-1 gap-0.5', !taken && 'text-muted-foreground')}>
                      <span className="font-medium break-all">{item.title}</span>
                      <span className={cn('text-xs', item.blocked && !item.settled ? 'text-[var(--status-warn-fg)]' : 'text-muted-foreground')}>{item.blocked ?? item.aside}</span>
                    </span>
                  </label>
                  {item.details.length > 0 && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      className="pointer-fine:size-8 shrink-0"
                      aria-label={t('choice.details', { name: item.title })}
                      aria-expanded={opened === item.id}
                      onClick={() => setOpened(opened === item.id ? null : item.id)}
                    >
                      <ChevronDown aria-hidden="true" className={cn('transition-transform', opened === item.id && 'rotate-180')} />
                    </Button>
                  )}
                </div>
                {opened === item.id && item.details.length > 0 && (
                  <ul className="bg-muted/40 max-h-40 overflow-y-auto overscroll-contain border-t px-3 py-2 font-mono text-xs leading-5">
                    {item.details.map((line) => (
                      <li key={line} className="break-all">
                        {line}
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            )
          })}
          {found.length === 0 && <li className="text-muted-foreground px-3 py-3 text-xs">{t('choice.none')}</li>}
        </ul>
        {pages > 1 && (
          <nav aria-label={t('pager.label')} className="flex items-center justify-between gap-2 border-t p-2">
            <Button type="button" variant="outline" size="sm" disabled={at === 0} onClick={() => setPage(at - 1)}>
              {t('pager.previous')}
            </Button>
            <span role="status" className="text-muted-foreground text-xs tabular-nums">
              {t('performance.pageOf', { page: at + 1, total: pages })}
            </span>
            <Button type="button" variant="outline" size="sm" disabled={at >= pages - 1} onClick={() => setPage(at + 1)}>
              {t('pager.next')}
            </Button>
          </nav>
        )}
      </div>
    </section>
  )
}
