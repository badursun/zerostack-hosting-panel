import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n/provider'
import { LANGUAGES } from '@/i18n/i18n'

export function App() {
  const { t, lang, setLanguage } = useI18n()
  return (
    <div className="min-h-dvh">
      <header className="flex items-center justify-between border-b px-4 py-3 sm:px-6">
        <span className="font-semibold">{t('app.name')}</span>
        <nav aria-label={t('language.label')} className="flex gap-1">
          {LANGUAGES.map((code) => (
            <Button
              key={code}
              size="sm"
              variant={code === lang ? 'secondary' : 'ghost'}
              aria-pressed={code === lang}
              onClick={() => setLanguage(code)}
            >
              {t(`language.${code}`)}
            </Button>
          ))}
        </nav>
      </header>
      <main className="mx-auto max-w-3xl px-4 py-10 sm:px-6">
        <h1 className="text-xl font-semibold">{t('shell.placeholder.title')}</h1>
        <p className="text-muted-foreground mt-2">{t('shell.placeholder.body')}</p>
      </main>
    </div>
  )
}
