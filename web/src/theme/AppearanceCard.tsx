import { Check, Monitor, Moon, Sun } from 'lucide-react'
import { SettingsCard } from '@/pages/SettingsCard'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { cn } from '@/lib/utils'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Status } from '@/ui/status'
import { useTheme } from './provider'
import { COLORS, type Color, type Mode } from './theme'

/** A miniature of the panel drawn with a theme's own colours. */
function ThemePreview({ color, dark }: { color: Color; dark: boolean }) {
  return (
    <span
      aria-hidden="true"
      data-theme={color}
      className={cn('bg-background flex h-20 w-full overflow-hidden rounded-md border', dark && 'dark')}
    >
      <span className="bg-sidebar flex w-1/4 flex-col gap-1 border-e p-1.5">
        <span className="bg-primary size-2.5" />
        <span className="bg-sidebar-accent mt-0.5 h-1.5" />
        <span className="bg-muted-foreground/30 h-1 w-3/4" />
        <span className="bg-muted-foreground/30 h-1 w-2/3" />
      </span>
      <span className="flex flex-1 flex-col gap-1.5 p-2">
        <span className="flex items-center justify-between">
          <span className="bg-foreground h-1.5 w-1/3" />
          <span className="bg-primary h-2.5 w-5" />
        </span>
        <span className="bg-card flex flex-1 flex-col justify-center gap-1.5 border px-1.5">
          <span className="bg-muted-foreground/60 h-1 w-3/4" />
          <span className="bg-muted-foreground/30 h-1 w-1/2" />
        </span>
      </span>
    </span>
  )
}

function Choice({ value, children }: { value: string; children: React.ReactNode }) {
  return (
    <RadioGroupItem
      value={value}
      className={cn(
        'hover:bg-accent/60 focus-visible:ring-ring/50 flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-sm font-normal outline-none focus-visible:ring-[3px] pointer-coarse:min-h-11',
        'data-[state=checked]:border-primary data-[state=checked]:ring-primary/30 data-[state=checked]:ring-2',
      )}
    >
      {children}
    </RadioGroupItem>
  )
}

/** Colour mode, theme, contrast and colour-blind-safe status colours (stored per browser). */
export function AppearanceCard() {
  const { t } = useI18n()
  const { theme, dark, setTheme } = useTheme()
  const modes: { mode: Mode; icon: typeof Sun; key: MessageKey }[] = [
    { mode: 'system', icon: Monitor, key: 'theme.mode.system' },
    { mode: 'light', icon: Sun, key: 'theme.mode.light' },
    { mode: 'dark', icon: Moon, key: 'theme.mode.dark' },
  ]
  return (
    <SettingsCard title={t('theme.title')} description={t('theme.hint')}>
      <div className="grid gap-5">
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">{t('theme.mode')}</legend>
          <RadioGroup aria-label={t('theme.mode')} value={theme.mode} onValueChange={(v) => setTheme({ mode: v as Mode })} className="flex flex-wrap gap-2">
            {modes.map(({ mode, icon: Icon, key }) => (
              <Choice key={mode} value={mode}>
                <Icon aria-hidden="true" className="size-4" />
                {t(key)}
              </Choice>
            ))}
          </RadioGroup>
        </fieldset>
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">{t('theme.color')}</legend>
          <RadioGroup aria-label={t('theme.color')} value={theme.color} onValueChange={(v) => setTheme({ color: v as Color })} className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-4">
            {COLORS.map((c) => (
              <RadioGroupItem
                key={c}
                value={c}
                className={cn(
                  'hover:bg-accent/60 focus-visible:ring-ring/50 grid min-w-0 cursor-pointer gap-2 rounded-lg border p-2 text-sm font-normal outline-none focus-visible:ring-[3px] pointer-coarse:min-h-11',
                  'data-[state=checked]:border-primary data-[state=checked]:ring-primary/30 data-[state=checked]:ring-2',
                )}
              >
                <ThemePreview color={c} dark={dark} />
                <span className="flex items-center justify-between gap-2 px-0.5">
                  {t(`theme.color.${c}`)}
                  {theme.color === c && <Check aria-hidden="true" className="text-primary size-4" />}
                </span>
              </RadioGroupItem>
            ))}
          </RadioGroup>
        </fieldset>
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">{t('theme.contrast')}</legend>
          <RadioGroup aria-label={t('theme.contrast')} value={theme.contrast} onValueChange={(v) => setTheme({ contrast: v as 'normal' | 'high' })} className="flex flex-wrap gap-2">
            <Choice value="normal">{t('theme.contrast.normal')}</Choice>
            <Choice value="high">{t('theme.contrast.high')}</Choice>
          </RadioGroup>
        </fieldset>
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">{t('theme.status')}</legend>
          <RadioGroup aria-label={t('theme.status')} value={theme.status} onValueChange={(v) => setTheme({ status: v as 'standard' | 'cvd' })} className="flex flex-wrap gap-2">
            <Choice value="standard">{t('theme.status.standard')}</Choice>
            <Choice value="cvd">{t('theme.status.cvd')}</Choice>
          </RadioGroup>
          <div className="flex flex-wrap gap-1.5 pt-1" aria-hidden="true">
            <Status kind="ok">{t('domain.status.live')}</Status>
            <Status kind="warn">{t('domain.status.waitingTLS')}</Status>
            <Status kind="bad">{t('domain.status.proxyError')}</Status>
          </div>
        </fieldset>
      </div>
    </SettingsCard>
  )
}
