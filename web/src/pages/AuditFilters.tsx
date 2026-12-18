import { useId, useState } from 'react'
import { ChevronDown, Search, SlidersHorizontal, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'
import {
  activeAuditFilterCount,
  auditActionGroups,
  auditActionLabel,
  auditResults,
  emptyAuditFilters,
  type AuditFiltersValue,
  type AuditResultFilter,
} from '@/lib/audit'
import { Select } from '@/ui/form'

type Props = {
  value: AuditFiltersValue
  onChange: (value: AuditFiltersValue) => void
  sites?: { id: string; name: string }[]
  className?: string
}

function FilterField({ id, label, children, className }: { id: string; label: string; children: React.ReactNode; className?: string }) {
  return (
    <div className={cn('grid content-start gap-1', className)}>
      <Label htmlFor={id} className="text-muted-foreground text-xs">
        {label}
      </Label>
      {children}
    </div>
  )
}

/** The audit filter bar: search, action, result, site and a date range. On phones the fields
 * other than search fold into a "Filters" button. The parent stores the value in the URL. */
export function AuditFilters({ value, onChange, sites = [], className }: Props) {
  const { t } = useI18n()
  const moreId = useId()
  const [open, setOpen] = useState(false)
  const count = activeAuditFilterCount(value)
  const set = (patch: Partial<AuditFiltersValue>) => onChange({ ...value, ...patch })
  return (
    <section aria-label={t('audit.filters')} className={cn('grid gap-3 border-b p-3', className)}>
      <div className="flex flex-wrap items-end gap-2">
        <FilterField id="audit-filter-search" label={t('audit.search')} className="min-w-48 flex-1">
          <div className="relative">
            <Search aria-hidden="true" className="text-muted-foreground absolute start-2.5 top-1/2 size-4 -translate-y-1/2" />
            <Input
              id="audit-filter-search"
              type="search"
              className="ps-8"
              maxLength={200}
              placeholder={t('audit.searchPlaceholder')}
              value={value.q}
              onChange={(e) => set({ q: e.target.value })}
            />
          </div>
        </FilterField>
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="w-full justify-between sm:hidden"
          aria-expanded={open}
          aria-controls={moreId}
          onClick={() => setOpen(!open)}
        >
          <span className="flex items-center gap-2">
            <SlidersHorizontal aria-hidden="true" />
            {t('audit.filters')}
            {count > 0 && <span className="bg-primary/10 text-primary px-1.5 text-xs tabular-nums">{count}</span>}
          </span>
          <ChevronDown aria-hidden="true" className={cn('size-4 transition-transform', open && 'rotate-180')} />
        </Button>
      </div>
      <div
        id={moreId}
        className={cn(
          'grid gap-2 sm:grid-cols-2 lg:grid-cols-[minmax(10rem,1fr)_minmax(8rem,1fr)_minmax(10rem,1fr)_9.5rem_9.5rem_auto]',
          !open && 'max-sm:hidden',
        )}
      >
        <FilterField id="audit-filter-action" label={t('audit.action')}>
          <Select
            id="audit-filter-action"
            className="w-full min-w-0"
            value={value.action}
            onChange={(e) => set({ action: e.target.value })}
          >
            <option value="">{t('audit.actionAll')}</option>
            {auditActionGroups.map((group) => (
              <optgroup key={group.key} label={t(group.label)}>
                <option value={group.key}>{t('audit.groupAll', { group: t(group.label) })}</option>
                {group.actions.map((action) => (
                  <option key={action} value={action}>
                    {auditActionLabel(t, action)}
                  </option>
                ))}
              </optgroup>
            ))}
          </Select>
        </FilterField>
        <FilterField id="audit-filter-result" label={t('audit.result')}>
          <Select
            id="audit-filter-result"
            className="w-full min-w-0"
            value={value.result}
            onChange={(e) => set({ result: e.target.value as AuditResultFilter })}
          >
            {auditResults.map((result) => (
              <option key={result} value={result}>
                {result ? t(`audit.result.${result}`) : t('audit.resultAll')}
              </option>
            ))}
          </Select>
        </FilterField>
        <FilterField id="audit-filter-site" label={t('audit.site')}>
          <Select id="audit-filter-site" className="w-full min-w-0" value={value.site} onChange={(e) => set({ site: e.target.value })}>
            <option value="">{t('audit.siteAll')}</option>
            {sites.map((site) => (
              <option key={site.id} value={site.id}>
                {site.name}
              </option>
            ))}
          </Select>
        </FilterField>
        <FilterField id="audit-filter-from" label={t('audit.dateFrom')}>
          <Input
            id="audit-filter-from"
            type="date"
            className="w-full"
            max={value.to || undefined}
            value={value.from}
            onChange={(e) => set({ from: e.target.value })}
          />
        </FilterField>
        <FilterField id="audit-filter-to" label={t('audit.dateTo')}>
          <Input
            id="audit-filter-to"
            type="date"
            className="w-full"
            min={value.from || undefined}
            value={value.to}
            onChange={(e) => set({ to: e.target.value })}
          />
        </FilterField>
        <div className="flex items-end sm:col-span-2 lg:col-span-1">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="w-full sm:w-auto"
            disabled={count === 0}
            onClick={() => onChange(emptyAuditFilters)}
          >
            <X aria-hidden="true" />
            {t('audit.reset')}
          </Button>
        </div>
      </div>
    </section>
  )
}
