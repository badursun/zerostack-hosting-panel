import { useI18n } from '@/i18n/provider'
import {
  activeAuditFilterCount,
  auditActionGroups,
  auditActionLabel,
  auditResults,
  emptyAuditFilters,
  type AuditFiltersValue,
  type AuditResultFilter,
} from '@/lib/audit'
import { DateRangePicker } from '@/ui/date-picker'
import { FilterBar, FilterField } from '@/ui/filter-bar'
import { Select } from '@/ui/select'

type Props = {
  value: AuditFiltersValue
  onChange: (value: AuditFiltersValue) => void
  sites?: { id: string; name: string }[]
}

/** The filters of the audit log. The parent stores the value in the URL. */
export function AuditFilters({ value, onChange, sites = [] }: Props) {
  const { t } = useI18n()
  const set = (patch: Partial<AuditFiltersValue>) => onChange({ ...value, ...patch })
  return (
    <FilterBar
      id="audit-filter"
      search={value.q}
      onSearch={(q) => set({ q })}
      placeholder={t('audit.searchPlaceholder')}
      count={activeAuditFilterCount(value)}
      onReset={() => onChange(emptyAuditFilters)}
      className="lg:grid-cols-[minmax(10rem,1fr)_minmax(8rem,1fr)_minmax(10rem,1fr)_minmax(12rem,1fr)_auto]"
    >
      <FilterField id="audit-filter-action" label={t('audit.action')}>
        <Select
          id="audit-filter-action"
          className="w-full min-w-0"
          value={value.action}
          onChange={(action) => set({ action })}
          options={[{ value: '', label: t('audit.actionAll') }]}
          groups={auditActionGroups.map((group) => ({
            label: t(group.label),
            options: [
              { value: group.key, label: t('audit.groupAll', { group: t(group.label) }) },
              ...group.actions.map((code) => ({ value: code, label: auditActionLabel(t, code) })),
            ],
          }))}
        />
      </FilterField>
      <FilterField id="audit-filter-result" label={t('audit.result')}>
        <Select
          id="audit-filter-result"
          className="w-full min-w-0"
          value={value.result}
          onChange={(result) => set({ result: result as AuditResultFilter })}
          options={auditResults.map((result) => ({
            value: result,
            label: result ? t(`audit.result.${result}`) : t('audit.resultAll'),
          }))}
        />
      </FilterField>
      <FilterField id="audit-filter-site" label={t('audit.site')}>
        <Select
          id="audit-filter-site"
          className="w-full min-w-0"
          value={value.site}
          onChange={(site) => set({ site })}
          options={[{ value: '', label: t('audit.siteAll') }, ...sites.map((site) => ({ value: site.id, label: site.name }))]}
        />
      </FilterField>
      <FilterField id="audit-filter-range" label={t('picker.dateRange')}>
        <DateRangePicker
          id="audit-filter-range"
          className="w-full min-w-0"
          value={{ from: value.from, to: value.to }}
          onChange={(range) => set({ from: range.from, to: range.to })}
        />
      </FilterField>
    </FilterBar>
  )
}
