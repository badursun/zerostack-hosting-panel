import { useState } from 'react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { ApiError } from '@/api/client'
import { useSession } from '@/auth/session'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { AuthLayout } from './AuthLayout'
import { Field } from './Field'

/** Sign-in: user name and password, then the code from the authenticator app (or a recovery
 * code) when two-factor sign-in is on. */
export function LoginScreen() {
  const { t } = useI18n()
  const { login } = useSession()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [step, setStep] = useState<'password' | 'code'>('password')
  const [useRecovery, setUseRecovery] = useState(false)
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  function restart() {
    setStep('password')
    setPassword('')
    setCode('')
    setUseRecovery(false)
    setError('')
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await login(username, password, step === 'code' ? (useRecovery ? { recovery_code: code } : { code }) : undefined)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.code_required') {
        setStep('code')
      } else {
        setError(errorMessage(t, err))
        if (step === 'code') setCode('')
        else setPassword('')
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <AuthLayout title={t('login.title')} description={step === 'code' ? t('login.codeSubtitle') : t('login.subtitle')}>
      <form onSubmit={submit} className="grid gap-4">
        {error && (
          <Alert variant="destructive" role="alert">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {step === 'password' ? (
          <>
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
          </>
        ) : useRecovery ? (
          <Field
            key="recovery"
            id="recovery-code"
            label={t('login.recoveryCode')}
            hint={t('login.recoveryHint')}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            required
            maxLength={32}
            value={code}
            onChange={(e) => setCode(e.target.value)}
          />
        ) : (
          <Field
            key="code"
            id="code"
            label={t('login.code')}
            hint={t('login.codeHint')}
            inputMode="numeric"
            autoComplete="one-time-code"
            pattern="[0-9 ]{6,7}"
            autoFocus
            required
            maxLength={7}
            value={code}
            onChange={(e) => setCode(e.target.value)}
          />
        )}
        <Button type="submit" disabled={busy}>
          {t('login.submit')}
        </Button>
        {step === 'code' && (
          <div className="flex flex-wrap justify-between gap-2 text-sm">
            <Button
              type="button"
              variant="link"
              className="h-auto p-0"
              onClick={() => {
                setUseRecovery((r) => !r)
                setCode('')
                setError('')
              }}
            >
              {useRecovery ? t('login.useApp') : t('login.useRecovery')}
            </Button>
            <Button type="button" variant="link" className="text-muted-foreground h-auto p-0" onClick={restart}>
              {t('login.startOver')}
            </Button>
          </div>
        )}
      </form>
    </AuthLayout>
  )
}
