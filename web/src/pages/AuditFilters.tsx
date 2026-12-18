import { Input } from '@/components/ui/input'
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
import { FilterBar, FilterField } from '@/ui/filter-bar'
import { Select } from '@/ui/form'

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
      className="lg:grid-cols-[minmax(10rem,1fr)_minmax(8rem,1fr)_minmax(10rem,1fr)_9.5rem_9.5rem_auto]"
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
    </FilterBar>
  )
}
