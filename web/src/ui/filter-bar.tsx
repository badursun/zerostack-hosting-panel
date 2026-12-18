import { useId, useState } from 'react'
import { ChevronDown, Search, SlidersHorizontal, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'

export function FilterField({ id, label, children, className }: { id: string; label: string; children: React.ReactNode; className?: string }) {
  return (
    <div className={cn('grid content-start gap-1', className)}>
      <Label htmlFor={id} className="text-muted-foreground text-xs">
        {label}
      </Label>
      {children}
    </div>
  )
}

type Props = {
  id: string
  search: string
  onSearch: (q: string) => void
  placeholder: string
  /** How many filters are set. */
  count: number
  onReset: () => void
  /** The other fields as FilterField; on phones they fold into a "Filters" button. */
  children: React.ReactNode
  className?: string
}

/** The bar above every log: search, the filters of that log and a way to clear them. */
export function FilterBar({ id, search, onSearch, placeholder, count, onReset, children, className }: Props) {
  const { t } = useI18n()
  const moreId = useId()
  const [open, setOpen] = useState(false)
  return (
    <section aria-label={t('audit.filters')} className="grid gap-3 border-b p-3">
      <div className="flex flex-wrap items-end gap-2">
        <FilterField id={`${id}-search`} label={t('audit.search')} className="min-w-48 flex-1">
          <div className="relative">
            <Search aria-hidden="true" className="text-muted-foreground absolute start-2.5 top-1/2 size-4 -translate-y-1/2" />
            <Input id={`${id}-search`} type="search" className="ps-8" maxLength={200} placeholder={placeholder} value={search} onChange={(e) => onSearch(e.target.value)} />
          </div>
        </FilterField>
        <Button type="button" variant="outline" size="sm" className="w-full justify-between sm:hidden" aria-expanded={open} aria-controls={moreId} onClick={() => setOpen(!open)}>
          <span className="flex items-center gap-2">
            <SlidersHorizontal aria-hidden="true" />
            {t('audit.filters')}
            {count > 0 && <span className="bg-primary/10 text-primary px-1.5 text-xs tabular-nums">{count}</span>}
          </span>
          <ChevronDown aria-hidden="true" className={cn('size-4 transition-transform', open && 'rotate-180')} />
        </Button>
      </div>
      <div id={moreId} className={cn('grid gap-2 sm:grid-cols-2', className, !open && 'max-sm:hidden')}>
        {children}
        <div className="flex items-end sm:col-span-2 lg:col-span-1">
          <Button type="button" variant="ghost" size="sm" className="w-full sm:w-auto" disabled={count === 0} onClick={onReset}>
            <X aria-hidden="true" />
            {t('audit.reset')}
          </Button>
        </div>
      </div>
    </section>
  )
}
