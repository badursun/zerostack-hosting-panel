import { Button } from '@/components/ui/button'
import { LANGUAGES } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'

export function LanguageSwitch() {
  const { t, lang, setLanguage } = useI18n()
  return (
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
  )
}
