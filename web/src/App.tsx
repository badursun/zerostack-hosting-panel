import { Button } from '@/components/ui/button'
import { useSession } from '@/auth/session'
import { useI18n } from '@/i18n/provider'
import { AppShell } from '@/layout/AppShell'
import { OnboardingScreen } from '@/screens/OnboardingScreen'
import { LoginScreen } from '@/screens/LoginScreen'
import { SetupScreen } from '@/screens/SetupScreen'
import { WhatsNewDialog } from '@/screens/WhatsNewDialog'

export function App() {
  const { t } = useI18n()
  const { session, loadError, reload } = useSession()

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
  if (session.onboarding) return <OnboardingScreen />
  return (
    <>
      <AppShell />
      <WhatsNewDialog />
    </>
  )
}
