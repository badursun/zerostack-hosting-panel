import { useState } from 'react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useSession } from '@/auth/session'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { AuthLayout } from './AuthLayout'
import { Field } from './Field'

export function LoginScreen() {
  const { t } = useI18n()
  const { login } = useSession()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await login(username, password)
    } catch (err) {
      setError(errorMessage(t, err))
      setPassword('')
    } finally {
      setBusy(false)
    }
  }

  return (
    <AuthLayout title={t('login.title')} description={t('login.subtitle')}>
      <form onSubmit={submit} className="grid gap-4">
        {error && (
          <Alert variant="destructive" role="alert">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        <Field
          id="username"
          label={t('login.username')}
          autoComplete="username"
          autoCapitalize="none"
          required
          value={username}
          onChange={(e) => setUsername(e.target.value)}
        />
        <Field
          id="password"
          type="password"
          label={t('login.password')}
          autoComplete="current-password"
          required
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
        <Button type="submit" disabled={busy}>
          {t('login.submit')}
        </Button>
      </form>
    </AuthLayout>
  )
}
