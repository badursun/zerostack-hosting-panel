import { LanguageSwitch } from '@/screens/LanguageSwitch'
import { useI18n } from '@/i18n/provider'

export function AuthLayout({ title, children }: { title: string; children: React.ReactNode }) {
  const { t } = useI18n()
  return (
    <div className="flex min-h-dvh flex-col">
      <header className="flex items-center justify-between px-4 py-3 sm:px-6">
        <span className="font-semibold">{t('app.name')}</span>
        <LanguageSwitch />
      </header>
      <main className="flex flex-1 items-start justify-center px-4 pt-[12vh] pb-10">
        <div className="w-full max-w-sm">
          <h1 className="mb-6 text-xl font-semibold">{title}</h1>
          {children}
        </div>
      </main>
    </div>
  )
}
