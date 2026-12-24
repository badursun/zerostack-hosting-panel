import { Check, ChevronDown, ChevronUp } from 'lucide-react'
import { Select as SelectPrimitive } from 'radix-ui'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'

export type SelectOption = { value: string; label: string; disabled?: boolean }
export type SelectOptionGroup = { label: string; options: readonly SelectOption[] }

export type SelectProps = {
  id?: string
  value: string
  onChange: (value: string) => void
  /** Flat options; combine with groups or use groups alone. */
  options?: readonly SelectOption[]
  /** Groups are rendered with a heading, like a native optgroup. */
  groups?: readonly SelectOptionGroup[]
  /** Shown when the value is empty and there is no option with an empty value. */
  placeholder?: string
  disabled?: boolean
  name?: string
  required?: boolean
  className?: string
  contentClassName?: string
  'aria-label'?: string
  'aria-labelledby'?: string
  'aria-describedby'?: string
  'aria-invalid'?: boolean
}

// Radix Select items cannot use an empty string as their value. An option with value "" is
// mapped to this sentinel, so an "All" choice can still be selected and reported as "".
const EMPTY_VALUE = '__zerostack_empty__'

function itemValue(value: string) {
  return value === '' ? EMPTY_VALUE : value
}

function SelectItems({ options }: { options: readonly SelectOption[] }) {
  return (
    <>
      {options.map((option) => (
        <SelectPrimitive.Item
          key={option.value || EMPTY_VALUE}
          value={itemValue(option.value)}
          disabled={option.disabled}
          className="focus:bg-accent focus:text-accent-foreground pointer-coarse:min-h-11 relative flex w-full cursor-default items-center gap-2 rounded-sm py-1.5 ps-8 pe-2 text-sm outline-hidden select-none data-[disabled]:pointer-events-none data-[disabled]:opacity-50"
        >
          <span className="absolute start-2 flex size-3.5 items-center justify-center">
            <SelectPrimitive.ItemIndicator>
              <Check aria-hidden="true" className="size-4" />
            </SelectPrimitive.ItemIndicator>
          </span>
          <SelectPrimitive.ItemText>{option.label}</SelectPrimitive.ItemText>
        </SelectPrimitive.Item>
      ))}
    </>
  )
}

/** A Radix Select with the panel's input look: grouped options, a selectable empty ("all")
 * value, keyboard navigation and a 44px touch height on coarse pointers. */
export function Select({
  id,
  value,
  onChange,
  options,
  groups,
  placeholder,
  disabled,
  name,
  required,
  className,
  contentClassName,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledby,
  'aria-describedby': ariaDescribedBy,
  'aria-invalid': ariaInvalid,
}: SelectProps) {
  const { t } = useI18n()
  const allOptions = [...(options ?? []), ...(groups ?? []).flatMap((group) => group.options)]
  const hasEmptyOption = allOptions.some((option) => option.value === '')
  const rootValue = value === '' ? (hasEmptyOption ? EMPTY_VALUE : '') : value
  return (
    <SelectPrimitive.Root
      value={rootValue}
      onValueChange={(next) => onChange(next === EMPTY_VALUE ? '' : next)}
      disabled={disabled}
      name={name}
      required={required}
    >
      <SelectPrimitive.Trigger
        id={id}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledby}
        aria-describedby={ariaDescribedBy}
        aria-invalid={ariaInvalid || undefined}
        className={cn(
          'border-input bg-background focus-visible:border-ring focus-visible:ring-ring/50 aria-invalid:border-destructive flex h-9 w-full min-w-0 max-w-full items-center justify-between gap-2 rounded-md border px-2.5 text-start text-sm whitespace-nowrap shadow-xs outline-none transition-[color,box-shadow] focus-visible:ring-[3px] disabled:cursor-not-allowed disabled:opacity-50 data-[placeholder]:text-muted-foreground pointer-coarse:min-h-11 [&>span]:min-w-0 [&>span]:flex-1 [&>span]:truncate',
          className,
        )}
      >
        <SelectPrimitive.Value placeholder={placeholder ?? t('picker.selectPlaceholder')} />
        <SelectPrimitive.Icon asChild>
          <ChevronDown aria-hidden="true" className="size-4 shrink-0 opacity-60" />
        </SelectPrimitive.Icon>
      </SelectPrimitive.Trigger>
      <SelectPrimitive.Portal>
        <SelectPrimitive.Content
          position="popper"
          sideOffset={4}
          collisionPadding={8}
          onEscapeKeyDown={(event) => event.stopPropagation()}
          className={cn(
            'bg-popover text-popover-foreground data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 relative z-50 max-h-(--radix-select-content-available-height) min-w-[var(--radix-select-trigger-width)] origin-(--radix-select-content-transform-origin) overflow-hidden rounded-md border shadow-md motion-reduce:animate-none!',
            contentClassName,
          )}
        >
          <SelectPrimitive.ScrollUpButton className="flex cursor-default items-center justify-center py-1">
            <ChevronUp aria-hidden="true" className="size-4" />
          </SelectPrimitive.ScrollUpButton>
          <SelectPrimitive.Viewport className="max-h-80 overflow-y-auto overscroll-contain p-1">
            {options && options.length > 0 && <SelectItems options={options} />}
            {groups?.map((group) => (
              <SelectPrimitive.Group key={group.label}>
                <SelectPrimitive.Label className="text-muted-foreground px-2 py-1.5 text-xs font-medium">{group.label}</SelectPrimitive.Label>
                <SelectItems options={group.options} />
              </SelectPrimitive.Group>
            ))}
          </SelectPrimitive.Viewport>
          <SelectPrimitive.ScrollDownButton className="flex cursor-default items-center justify-center py-1">
            <ChevronDown aria-hidden="true" className="size-4" />
          </SelectPrimitive.ScrollDownButton>
        </SelectPrimitive.Content>
      </SelectPrimitive.Portal>
    </SelectPrimitive.Root>
  )
}
