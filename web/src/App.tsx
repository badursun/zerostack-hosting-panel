import { Button } from '@/components/ui/button'
import { useSession } from '@/auth/session'
import { useI18n } from '@/i18n/provider'
import { LanguageSwitch } from '@/screens/LanguageSwitch'
import { LoginScreen } from '@/screens/LoginScreen'
import { SetupScreen } from '@/screens/SetupScreen'

export function App() {
  const { t } = useI18n()
  const { session, loadError, reload, logout } = useSession()

  if (loadError) {
    return (
      <main className="mx-auto max-w-sm px-4 pt-[20vh] text-center">
        <p className="mb-4">{t('errors.network')}</p>
        <Button variant="outline" onClick={() => void reload()}>
          {t('common.retry')}
        </Button>
      </main>
    )
  }
  if (!session) return null
  if (!session.authenticated) return session.setup_required ? <SetupScreen /> : <LoginScreen />

  return (
    <div className="min-h-dvh">
      <header className="flex items-center justify-between gap-2 border-b px-4 py-3 sm:px-6">
        <span className="font-semibold">{t('app.name')}</span>
        <div className="flex items-center gap-2">
          <LanguageSwitch />
          <Button variant="outline" size="sm" onClick={() => void logout()}>
            {t('shell.logout')}
          </Button>
        </div>
      </header>
      <main className="mx-auto max-w-3xl px-4 py-10 sm:px-6">
        <h1 className="text-xl font-semibold">{t('shell.placeholder.title')}</h1>
        <p className="text-muted-foreground mt-2">{t('shell.placeholder.body')}</p>
        <p className="text-muted-foreground mt-6 text-sm">{t('shell.signedInAs', { username: session.username ?? '' })}</p>
      </main>
    </div>
  )
}
