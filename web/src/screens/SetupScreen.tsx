import { useState } from 'react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useSession } from '@/auth/session'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { AuthLayout } from './AuthLayout'
import { Field } from './Field'

const MIN_PASSWORD = 12

export function SetupScreen() {
  const { t } = useI18n()
  const { setup } = useSession()
  const [token, setToken] = useState('')
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (password !== repeat) {
      setError(t('setup.mismatch'))
      return
    }
    setBusy(true)
    setError('')
    try {
      await setup(token.trim(), username, password)
    } catch (err) {
      setError(errorMessage(t, err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <AuthLayout title={t('setup.title')}>
      <p className="text-muted-foreground mb-6 text-sm">{t('setup.intro')}</p>
      <form onSubmit={submit} className="grid gap-4">
        {error && (
          <Alert variant="destructive" role="alert">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        <Field
          id="token"
          label={t('setup.token')}
          hint={t('setup.tokenHint')}
          autoComplete="off"
          required
          value={token}
          onChange={(e) => setToken(e.target.value)}
        />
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
          id="new-password"
          type="password"
          label={t('setup.password')}
          hint={t('setup.passwordHint', { min: MIN_PASSWORD })}
          autoComplete="new-password"
          minLength={MIN_PASSWORD}
          required
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
        <Field
          id="repeat-password"
          type="password"
          label={t('setup.repeat')}
          autoComplete="new-password"
          required
          value={repeat}
          onChange={(e) => setRepeat(e.target.value)}
        />
        <Button type="submit" disabled={busy}>
          {t('setup.submit')}
        </Button>
      </form>
    </AuthLayout>
  )
}
