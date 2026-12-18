import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { useI18n } from '@/i18n/provider'
import { DatePicker, DateRangePicker, type DateRangeValue } from '@/ui/date-picker'
import { Select } from '@/ui/select'

function Inner() {
  const { t, lang, setLanguage } = useI18n()
  const [open, setOpen] = useState(false)
  const [value, setValue] = useState('')
  const [date, setDate] = useState('')
  const [range, setRange] = useState<DateRangeValue>({ from: '', to: '' })
  return (
    <main className="grid gap-4 p-4 sm:p-6">
      <div className="flex gap-2">
        <Button type="button" onClick={() => setLanguage('en')} aria-pressed={lang === 'en'}>
          English
        </Button>
        <Button type="button" onClick={() => setLanguage('tr')} aria-pressed={lang === 'tr'}>
          Türkçe
        </Button>
      </div>
      <Button type="button" data-testid="open-sheet" onClick={() => setOpen(true)}>
        {t('settings.title')}
      </Button>
      <output data-testid="outside-select-value">{value}</output>
      <StackableSheet open={open} onOpenChange={setOpen} title={t('settings.title')} size="md">
        <div className="grid gap-5">
          <div className="grid gap-1.5">
            <Label htmlFor="pick-select">{t('audit.action')}</Label>
            <Select
              id="pick-select"
              value={value}
              onChange={setValue}
              placeholder={t('picker.selectPlaceholder')}
              options={[
                { value: '', label: t('audit.actionAll') },
                { value: 'site.create', label: t('audit.action.site.create') },
                { value: 'auth.login', label: t('audit.action.auth.login') },
              ]}
              groups={[
                {
                  label: t('audit.filter.files'),
                  options: [
                    { value: 'file.write', label: t('audit.action.file.write') },
                    { value: 'file.delete', label: t('audit.action.file.delete') },
                  ],
                },
              ]}
            />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="pick-date">{t('picker.chooseDate')}</Label>
            <DatePicker id="pick-date" value={date} onChange={setDate} />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="pick-range">{t('picker.dateRange')}</Label>
            <DateRangePicker id="pick-range" value={range} onChange={setRange} />
          </div>
          <div className="grid gap-1 text-xs">
            <output data-testid="select-value">{value}</output>
            <output data-testid="date-value">{date}</output>
            <output data-testid="range-value">{range.from ? `${range.from}..${range.to}` : ''}</output>
          </div>
          <Button type="button" variant="outline" data-testid="after-pickers">
            {t('common.save')}
          </Button>
        </div>
      </StackableSheet>
    </main>
  )
}

export function PickersHarness() {
  return <Inner />
}
