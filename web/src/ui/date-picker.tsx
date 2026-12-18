import { useCallback, useId, useRef, useState, useSyncExternalStore } from 'react'
import { CalendarDays, ChevronDown, ChevronsLeft, ChevronsRight, X } from 'lucide-react'
import { Popover as PopoverPrimitive } from 'radix-ui'
import { DayPicker } from 'react-day-picker'
import { enUS } from 'react-day-picker/locale/en-US'
import { tr } from 'react-day-picker/locale/tr'
import { Button } from '@/components/ui/button'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatDate, todayISO } from '@/lib/format'
import { cn } from '@/lib/utils'

export type DatePickerProps = {
  id?: string
  value: string
  onChange: (value: string) => void
  placeholder?: string
  required?: boolean
  disabled?: boolean
  className?: string
  'aria-label'?: string
  'aria-labelledby'?: string
  'aria-describedby'?: string
}

export type DateRangeValue = { from: string; to: string }

export type DateRangePickerProps = {
  id?: string
  value: DateRangeValue
  onChange: (value: DateRangeValue) => void
  placeholder?: string
  disabled?: boolean
  className?: string
  'aria-label'?: string
  'aria-labelledby'?: string
  'aria-describedby'?: string
}

export type DateRangePreset = 'today' | 'last7' | 'last30' | 'last90' | 'thisMonth' | 'lastMonth'

const ymdPattern = /^\d{4}-\d{2}-\d{2}$/

/** A YYYY-MM-DD string as a local calendar date at noon; no time zone shift. */
export function parseYMD(value: string): Date | undefined {
  if (!ymdPattern.test(value)) return undefined
  const [y, m, d] = value.split('-').map(Number)
  if (!y || !m || !d) return undefined
  const date = new Date(y, m - 1, d, 12, 0, 0, 0)
  return date.getFullYear() === y && date.getMonth() === m - 1 && date.getDate() === d ? date : undefined
}

/** A calendar date as YYYY-MM-DD from its local year, month and day. */
export function toYMD(date: Date): string {
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
}

function addDays(date: Date, days: number): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate() + days, 12, 0, 0, 0)
}

function startOfMonth(date: Date): Date {
  return new Date(date.getFullYear(), date.getMonth(), 1, 12, 0, 0, 0)
}

function endOfMonth(date: Date): Date {
  return new Date(date.getFullYear(), date.getMonth() + 1, 0, 12, 0, 0, 0)
}

/** The inclusive calendar dates of a preset, relative to `today` (defaults to the browser date). */
export function dateRangePreset(preset: DateRangePreset, today = parseYMD(todayISO()) ?? new Date()): DateRangeValue {
  switch (preset) {
    case 'today':
      return { from: toYMD(today), to: toYMD(today) }
    case 'last7':
      return { from: toYMD(addDays(today, -6)), to: toYMD(today) }
    case 'last30':
      return { from: toYMD(addDays(today, -29)), to: toYMD(today) }
    case 'last90':
      return { from: toYMD(addDays(today, -89)), to: toYMD(today) }
    case 'thisMonth':
      return { from: toYMD(startOfMonth(today)), to: toYMD(today) }
    case 'lastMonth': {
      const previous = new Date(today.getFullYear(), today.getMonth() - 1, 1, 12, 0, 0, 0)
      return { from: toYMD(startOfMonth(previous)), to: toYMD(endOfMonth(previous)) }
    }
  }
}

const rangePresets: readonly { preset: DateRangePreset; label: MessageKey }[] = [
  { preset: 'today', label: 'picker.preset.today' },
  { preset: 'last7', label: 'picker.preset.last7' },
  { preset: 'last30', label: 'picker.preset.last30' },
  { preset: 'last90', label: 'picker.preset.last90' },
  { preset: 'thisMonth', label: 'picker.preset.thisMonth' },
  { preset: 'lastMonth', label: 'picker.preset.lastMonth' },
]

function formatRange(lang: Parameters<typeof formatDate>[0], value: DateRangeValue, placeholder: string): string {
  if (!value.from && !value.to) return placeholder
  if (!value.from || !value.to) return formatDate(lang, value.from || value.to)
  const from = parseYMD(value.from)
  const to = parseYMD(value.to)
  if (!from || !to) return formatDate(lang, value.from)
  const formatter = new Intl.DateTimeFormat(lang, { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' })
  const utc = (date: Date) => new Date(Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()))
  return formatter.formatRange(utc(from), utc(to))
}

type DraftRange = { from: Date | undefined; to?: Date }

function rangeFromStrings(value: DateRangeValue): DraftRange | undefined {
  const from = parseYMD(value.from)
  const to = parseYMD(value.to)
  if (!from && !to) return undefined
  return { from: from ?? to, to: from && to ? to : undefined }
}

function useTwoMonths(): boolean {
  const query = '(min-width: 768px)'
  const subscribe = useCallback((notify: () => void) => {
    const list = window.matchMedia(query)
    list.addEventListener('change', notify)
    return () => list.removeEventListener('change', notify)
  }, [])
  return useSyncExternalStore(
    subscribe,
    () => window.matchMedia(query).matches,
    () => false,
  )
}

const calendarClassNames = {
  root: 'relative',
  months: 'picker-months flex flex-col gap-4 sm:flex-row sm:gap-5',
  month: 'picker-month relative grid gap-2',
  nav: 'absolute inset-x-0 top-0 z-10 flex items-center justify-between',
  button_previous:
    'focus-visible:ring-ring/50 text-muted-foreground hover:bg-accent hover:text-accent-foreground inline-flex size-8 items-center justify-center rounded-md outline-none transition-colors focus-visible:ring-[3px] disabled:pointer-events-none disabled:opacity-40 pointer-coarse:size-11',
  button_next:
    'focus-visible:ring-ring/50 text-muted-foreground hover:bg-accent hover:text-accent-foreground inline-flex size-8 items-center justify-center rounded-md outline-none transition-colors focus-visible:ring-[3px] disabled:pointer-events-none disabled:opacity-40 pointer-coarse:size-11',
  chevron: 'size-4',
  month_caption: 'flex h-8 items-center justify-center px-10 pointer-coarse:h-11',
  caption_label: 'text-sm font-medium',
  month_grid: 'w-full border-collapse',
  weekdays: 'flex',
  weekday: 'picker-weekday text-muted-foreground flex size-9 items-center justify-center text-xs font-normal select-none pointer-coarse:size-11',
  weeks: 'flex flex-col gap-0.5',
  week: 'flex w-full',
  day: 'relative size-9 p-0 text-center text-sm pointer-coarse:size-11',
  day_button:
    'focus-visible:ring-ring/50 hover:bg-accent hover:text-accent-foreground inline-flex size-9 items-center justify-center rounded-md font-normal outline-none transition-colors focus-visible:ring-[3px] disabled:pointer-events-none disabled:opacity-50 pointer-coarse:size-11',
  selected: '[&>button]:bg-primary [&>button]:text-primary-foreground [&>button]:hover:bg-primary [&>button]:hover:text-primary-foreground',
  range_start: '[&>button]:rounded-e-none',
  range_middle: '[&>button]:rounded-none [&>button]:bg-accent [&>button]:text-accent-foreground [&>button]:hover:bg-accent',
  range_end: '[&>button]:rounded-s-none',
  today: '[&>button]:font-semibold [&>button]:ring-1 [&>button]:ring-ring/50',
  outside: '[&>button]:text-muted-foreground [&>button]:opacity-45',
  disabled: '[&>button]:opacity-40',
  hidden: 'invisible',
}

function localeFor(lang: 'en' | 'tr') {
  return lang === 'tr' ? tr : enUS
}

function weekStart(lang: 'en' | 'tr'): 0 | 1 {
  return lang === 'tr' ? 1 : 0
}

function PopoverContent({ children, returnFocus }: { children: React.ReactNode; returnFocus?: React.RefObject<HTMLElement | null> }) {
  return (
    <PopoverPrimitive.Portal>
      <PopoverPrimitive.Content
        align="start"
        sideOffset={4}
        collisionPadding={8}
        onEscapeKeyDown={(event) => event.stopPropagation()}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          returnFocus?.current?.focus()
        }}
        className="date-popover bg-popover text-popover-foreground data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 z-50 max-h-(--radix-popper-available-height) max-w-[calc(100vw-1rem)] origin-(--radix-popover-content-transform-origin) overflow-y-auto overscroll-contain rounded-md border p-3 shadow-md outline-none motion-reduce:animate-none! sm:p-4"
      >
        {children}
      </PopoverPrimitive.Content>
    </PopoverPrimitive.Portal>
  )
}

/** A single calendar date; the value is a YYYY-MM-DD string or "". */
export function DatePicker({
  id,
  value,
  onChange,
  placeholder,
  required,
  disabled,
  className,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledby,
  'aria-describedby': ariaDescribedBy,
}: DatePickerProps) {
  const { t, lang } = useI18n()
  const [open, setOpen] = useState(false)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const valueId = useId()
  const parsed = parseYMD(value)
  const display = parsed ? formatDate(lang, toYMD(parsed)) : ''
  const text = display || placeholder || t('picker.chooseDate')
  return (
    <PopoverPrimitive.Root open={open} onOpenChange={setOpen}>
      <PopoverPrimitive.Trigger asChild>
        <Button
          ref={triggerRef}
          type="button"
          id={id}
          variant="outline"
          disabled={disabled}
          aria-label={ariaLabel}
          aria-labelledby={ariaLabelledby}
          aria-describedby={[ariaDescribedBy, valueId].filter(Boolean).join(' ')}
          className={cn('w-full justify-start gap-2 text-start font-normal', !display && 'text-muted-foreground', className)}
        >
          <CalendarDays aria-hidden="true" className="size-4 shrink-0 opacity-70" />
          {/* A <label> replaces this text as the name, so it is the description too. */}
          <span id={valueId} className="min-w-0 flex-1 truncate">
            {text}
          </span>
          <ChevronDown aria-hidden="true" className="size-4 shrink-0 opacity-60" />
        </Button>
      </PopoverPrimitive.Trigger>
      <PopoverContent returnFocus={triggerRef}>
        <SingleCalendar value={value} onChange={onChange} onClose={() => setOpen(false)} required={required} />
      </PopoverContent>
    </PopoverPrimitive.Root>
  )
}

function SingleCalendar({
  value,
  onChange,
  onClose,
  required,
}: {
  value: string
  onChange: (value: string) => void
  onClose: () => void
  required?: boolean
}) {
  const { t, lang } = useI18n()
  const [draft, setDraft] = useState<Date | undefined>(() => parseYMD(value))
  const today = parseYMD(todayISO())
  const [month, setMonth] = useState(() => startOfMonth(draft ?? today ?? new Date()))
  const year = (by: number) => setMonth(new Date(month.getFullYear() + by, month.getMonth(), 1, 12))
  function choose(date: Date | undefined) {
    if (!date && required) return
    setDraft(date)
    onChange(date ? toYMD(date) : '')
    onClose()
  }
  return (
    <div className="grid gap-3">
      {/* End dates are often a year or more away. */}
      <div className="flex items-center justify-between border-b pb-2">
        <Button type="button" variant="ghost" size="icon" className="size-8 pointer-coarse:size-11" aria-label={t('picker.previousYear')} onClick={() => year(-1)}>
          <ChevronsLeft aria-hidden="true" />
        </Button>
        <span aria-live="polite" className="text-sm font-medium tabular-nums">
          {month.getFullYear()}
        </span>
        <Button type="button" variant="ghost" size="icon" className="size-8 pointer-coarse:size-11" aria-label={t('picker.nextYear')} onClick={() => year(1)}>
          <ChevronsRight aria-hidden="true" />
        </Button>
      </div>
      <DayPicker
        mode="single"
        month={month}
        onMonthChange={setMonth}
        selected={draft}
        onSelect={(date) => choose(date)}
        locale={localeFor(lang)}
        weekStartsOn={weekStart(lang)}
        showOutsideDays
        classNames={calendarClassNames}
      />
      <div className="flex flex-wrap items-center gap-1 border-t pt-2">
        <Button type="button" variant="ghost" size="sm" disabled={!today} onClick={() => today && choose(today)}>
          {t('picker.today')}
        </Button>
        {!required && (
          <Button type="button" variant="ghost" size="sm" onClick={() => choose(undefined)}>
            <X aria-hidden="true" />
            {t('picker.clear')}
          </Button>
        )}
      </div>
    </div>
  )
}

/** A from–to calendar range chosen in one popover, with quick range presets and clear. */
export function DateRangePicker({
  id,
  value,
  onChange,
  placeholder,
  disabled,
  className,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledby,
  'aria-describedby': ariaDescribedBy,
}: DateRangePickerProps) {
  const { t, lang } = useI18n()
  const [open, setOpen] = useState(false)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const contentId = useId()
  const valueId = useId()
  const text = formatRange(lang, value, placeholder || t('picker.dateRange'))
  const empty = !value.from && !value.to
  return (
    <PopoverPrimitive.Root open={open} onOpenChange={setOpen}>
      <PopoverPrimitive.Trigger asChild>
        <Button
          ref={triggerRef}
          type="button"
          id={id}
          variant="outline"
          disabled={disabled}
          aria-label={ariaLabel}
          aria-labelledby={ariaLabelledby}
          aria-describedby={[ariaDescribedBy, valueId].filter(Boolean).join(' ')}
          className={cn('w-full justify-start gap-2 text-start font-normal', empty && 'text-muted-foreground', className)}
        >
          <CalendarDays aria-hidden="true" className="size-4 shrink-0 opacity-70" />
          {/* A <label> replaces this text as the name, so it is the description too. */}
          <span id={valueId} className="min-w-0 flex-1 truncate">
            {text}
          </span>
          <ChevronDown aria-hidden="true" className="size-4 shrink-0 opacity-60" />
        </Button>
      </PopoverPrimitive.Trigger>
      <PopoverContent returnFocus={triggerRef}>
        <RangeCalendar contentId={contentId} value={value} onChange={onChange} onClose={() => setOpen(false)} />
      </PopoverContent>
    </PopoverPrimitive.Root>
  )
}

function RangeCalendar({
  value,
  onChange,
  onClose,
  contentId,
}: {
  value: DateRangeValue
  onChange: (value: DateRangeValue) => void
  onClose: () => void
  contentId: string
}) {
  const { t, lang } = useI18n()
  const twoMonths = useTwoMonths()
  const [draft, setDraft] = useState<DraftRange | undefined>(() => rangeFromStrings(value))
  const [today] = useState(() => parseYMD(todayISO()) ?? new Date())
  function commit(next: DateRangeValue) {
    onChange(next)
    onClose()
  }
  return (
    <div id={contentId} className="grid gap-3 sm:flex sm:gap-4">
      <div className="grid gap-1 sm:w-36 sm:content-start">
        <span className="text-muted-foreground px-2 text-xs font-medium max-sm:sr-only">{t('picker.presets')}</span>
        <div
          role="group"
          aria-label={t('picker.presets')}
          className="flex gap-1 overflow-x-auto pb-1 sm:grid sm:grid-cols-1 sm:overflow-visible sm:pb-0"
        >
          {rangePresets.map(({ preset, label }) => (
            <Button
              key={preset}
              type="button"
              variant="ghost"
              size="sm"
              className="shrink-0 justify-start font-normal"
              onClick={() => {
                const next = dateRangePreset(preset)
                setDraft(rangeFromStrings(next))
                commit(next)
              }}
            >
              {t(label)}
            </Button>
          ))}
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="text-muted-foreground shrink-0 justify-start font-normal"
            onClick={() => {
              setDraft(undefined)
              commit({ from: '', to: '' })
            }}
          >
            <X aria-hidden="true" />
            {t('picker.clear')}
          </Button>
        </div>
      </div>
      <div className="min-w-0">
        <DayPicker
          mode="range"
          selected={draft}
          onSelect={(range) => {
            if (range?.from && range.to) {
              setDraft(range)
              commit({ from: toYMD(range.from), to: toYMD(range.to) })
            } else {
              setDraft(range ?? undefined)
            }
          }}
          // The chosen range, or the latest months: ranges filter what already happened.
          defaultMonth={draft?.from ?? startOfMonth(twoMonths ? addDays(startOfMonth(today), -1) : today)}
          endMonth={today}
          disabled={{ after: today }}
          numberOfMonths={twoMonths ? 2 : 1}
          locale={localeFor(lang)}
          weekStartsOn={weekStart(lang)}
          // Side by side, a day of the next month would be shown twice.
          showOutsideDays={!twoMonths}
          resetOnSelect
          classNames={calendarClassNames}
        />
      </div>
    </div>
  )
}
