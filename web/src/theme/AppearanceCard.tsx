import { Check, Monitor, Moon, Sun } from 'lucide-react'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { cn } from '@/lib/utils'
import { Status } from '@/ui/status'
import { useTheme } from './provider'
import { ACCENTS, type Accent, type Mode } from './theme'

const swatch: Record<Accent, string> = {
  blue: 'bg-[oklch(0.546_0.215_262.9)]',
  violet: 'bg-[oklch(0.541_0.247_293)]',
  emerald: 'bg-[oklch(0.527_0.137_150)]',
  orange: 'bg-[oklch(0.553_0.195_38.4)]',
  rose: 'bg-[oklch(0.514_0.222_16.9)]',
  slate: 'bg-[oklch(0.279_0.041_260)]',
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

/** Colour mode, accent, contrast and colour-blind-safe status colours (stored per browser). */
export function AppearanceCard() {
  const { t } = useI18n()
  const { theme, setTheme } = useTheme()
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
          <legend className="mb-2 text-sm font-medium">{t('theme.accent')}</legend>
          <div role="radiogroup" className="flex flex-wrap gap-2">
            {ACCENTS.map((a) => (
              <Choice key={a} selected={theme.accent === a} onClick={() => setTheme({ accent: a })} label={t(`theme.accent.${a}`)}>
                <span aria-hidden="true" className={cn('flex size-4 items-center justify-center rounded-full text-white', swatch[a])}>
                  {theme.accent === a && <Check className="size-3" />}
                </span>
                {t(`theme.accent.${a}`)}
              </Choice>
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
