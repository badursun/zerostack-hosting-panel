import { Check, Monitor, Moon, Sun } from 'lucide-react'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { cn } from '@/lib/utils'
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
        <span className="bg-primary size-2.5 rounded-[3px]" />
        <span className="bg-sidebar-accent mt-0.5 h-1.5 rounded-full" />
        <span className="bg-muted-foreground/30 h-1 w-3/4 rounded-full" />
        <span className="bg-muted-foreground/30 h-1 w-2/3 rounded-full" />
      </span>
      <span className="flex flex-1 flex-col gap-1.5 p-2">
        <span className="flex items-center justify-between">
          <span className="bg-foreground h-1.5 w-1/3 rounded-full" />
          <span className="bg-primary h-2.5 w-5 rounded-[3px]" />
        </span>
        <span className="bg-card flex flex-1 flex-col justify-center gap-1.5 rounded border px-1.5">
          <span className="bg-muted-foreground/60 h-1 w-3/4 rounded-full" />
          <span className="bg-muted-foreground/30 h-1 w-1/2 rounded-full" />
        </span>
      </span>
    </span>
  )
}

function Choice({ selected, onClick, children, label }: { selected: boolean; onClick: () => void; children: React.ReactNode; label: string }) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={selected}
      aria-label={label}
      onClick={onClick}
      className={cn(
        'hover:bg-accent/60 focus-visible:ring-ring/50 flex items-center gap-2 rounded-lg border px-3 py-2 text-sm outline-none focus-visible:ring-[3px]',
        selected && 'border-primary ring-primary/30 ring-2',
      )}
    >
      {children}
    </button>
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
    <Card>
      <CardHeader>
        <CardTitle>{t('theme.title')}</CardTitle>
        <CardDescription>{t('theme.hint')}</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-5">
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">{t('theme.mode')}</legend>
          <div role="radiogroup" className="flex flex-wrap gap-2">
            {modes.map(({ mode, icon: Icon, key }) => (
              <Choice key={mode} selected={theme.mode === mode} onClick={() => setTheme({ mode })} label={t(key)}>
                <Icon aria-hidden="true" className="size-4" />
                {t(key)}
              </Choice>
            ))}
          </div>
        </fieldset>
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">{t('theme.color')}</legend>
          <div role="radiogroup" className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-4">
            {COLORS.map((c) => (
              <button
                key={c}
                type="button"
                role="radio"
                aria-checked={theme.color === c}
                aria-label={t(`theme.color.${c}`)}
                onClick={() => setTheme({ color: c })}
                className={cn(
                  'hover:bg-accent/60 focus-visible:ring-ring/50 grid gap-2 rounded-lg border p-2 text-sm outline-none focus-visible:ring-[3px]',
                  theme.color === c && 'border-primary ring-primary/30 ring-2',
                )}
              >
                <ThemePreview color={c} dark={dark} />
                <span className="flex items-center justify-between gap-2 px-0.5">
                  {t(`theme.color.${c}`)}
                  {theme.color === c && <Check aria-hidden="true" className="text-primary size-4" />}
                </span>
              </button>
            ))}
          </div>
        </fieldset>
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">{t('theme.contrast')}</legend>
          <div role="radiogroup" className="flex flex-wrap gap-2">
            <Choice selected={theme.contrast === 'normal'} onClick={() => setTheme({ contrast: 'normal' })} label={t('theme.contrast.normal')}>
              {t('theme.contrast.normal')}
            </Choice>
            <Choice selected={theme.contrast === 'high'} onClick={() => setTheme({ contrast: 'high' })} label={t('theme.contrast.high')}>
              {t('theme.contrast.high')}
            </Choice>
          </div>
        </fieldset>
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">{t('theme.status')}</legend>
          <div role="radiogroup" className="flex flex-wrap gap-2">
            <Choice selected={theme.status === 'standard'} onClick={() => setTheme({ status: 'standard' })} label={t('theme.status.standard')}>
              {t('theme.status.standard')}
            </Choice>
            <Choice selected={theme.status === 'cvd'} onClick={() => setTheme({ status: 'cvd' })} label={t('theme.status.cvd')}>
              {t('theme.status.cvd')}
            </Choice>
          </div>
          <div className="flex flex-wrap gap-1.5 pt-1" aria-hidden="true">
            <Status kind="ok">{t('domain.status.live')}</Status>
            <Status kind="warn">{t('domain.status.waitingTLS')}</Status>
            <Status kind="bad">{t('domain.status.proxyError')}</Status>
          </div>
        </fieldset>
      </CardContent>
    </Card>
  )
}
