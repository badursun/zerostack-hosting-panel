import { useState } from 'react'
import { Link } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { MoreHorizontal, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { Copyable } from '@/ui/copyable'
import { ErrorAlert, Field, SecretField } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { StatusText } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'

type TwoFactorState = { enabled: boolean; enabled_at?: number; recovery_left: number }
type Secret = { secret: string; uri: string; qr_svg: string }
type Codes = { recovery_codes: string[] }

const key = ['account', '2fa'] as const

export function useTwoFactor() {
  return useQuery({ queryKey: key, queryFn: () => api<TwoFactorState>('GET', '/api/account/2fa') })
}

/** On the overview: few recovery codes left (after signing in with them), so new ones are made in time. */
export function TwoFactorNotice() {
  const { t } = useI18n()
  const s = useTwoFactor().data
  if (!s?.enabled || s.recovery_left > 2) return null
  return (
    <Notice kind="warn">
      <p>{t('twofa.lowNotice', { count: s.recovery_left })}</p>
      <Link to="/settings/security" className="w-fit font-medium underline underline-offset-4">
        {t('twofa.newCodes')}
      </Link>
    </Notice>
  )
}

/** Settings → Security: two-factor sign-in with an authenticator app (TOTP). */
export function TwoFactorSection() {
  const { t, lang } = useI18n()
  const state = useTwoFactor()
  const [sheet, setSheet] = useState<'on' | 'off' | 'codes' | null>(null)
  const s = state.data
  return (
    <SettingsCard title={t('twofa.title')} description={t('twofa.hint')}>
      <div className="grid min-w-0 gap-3">
        {state.isPending && <Skeleton className="h-10 w-full" />}
        <ErrorAlert message={state.isError ? errorMessage(t, state.error) : ''} />
        {s && !s.enabled && (
          <div className="flex flex-wrap items-center gap-3">
            <StatusText kind="muted">{t('twofa.off')}</StatusText>
            <Button variant="outline" size="sm" onClick={() => setSheet('on')}>
              {t('twofa.turnOn')}
            </Button>
          </div>
        )}
        {s?.enabled && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <StatusText kind="ok">{t('twofa.on', { date: formatDateTime(lang, s.enabled_at ?? 0) })}</StatusText>
            <StatusText kind={s.recovery_left <= 2 ? 'warn' : 'muted'}>{t('twofa.recoveryLeft', { count: s.recovery_left })}</StatusText>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" className="pointer-fine:size-8" aria-label={t('twofa.actions')}>
                  <MoreHorizontal aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start">
                <DropdownMenuItem onSelect={() => setSheet('codes')}>{t('twofa.newCodes')}</DropdownMenuItem>
                <DropdownMenuItem variant="destructive" onSelect={() => setSheet('off')}>
                  {t('twofa.turnOff')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        )}
      </div>
      <StackableSheet open={sheet === 'on'} onOpenChange={(o) => !o && setSheet(null)} title={t('twofa.turnOn')} size="md">
        {sheet === 'on' && <TurnOn onDone={() => setSheet(null)} />}
      </StackableSheet>
      <StackableSheet open={sheet === 'codes' || sheet === 'off'} onOpenChange={(o) => !o && setSheet(null)} title={sheet === 'off' ? t('twofa.turnOff') : t('twofa.newCodes')} size="md">
        {(sheet === 'codes' || sheet === 'off') && <Confirmed action={sheet} onDone={() => setSheet(null)} />}
      </StackableSheet>
    </SettingsCard>
  )
}

/** The recovery codes, shown once, with one copy button for all of them. */
function RecoveryCodes({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const { t } = useI18n()
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4">
      <Notice kind="warn">
        <p className="font-medium">{t('twofa.codesTitle')}</p>
        <p>{t('twofa.codesOnce')}</p>
      </Notice>
      <ul aria-label={t('twofa.codesList')} className="grid grid-cols-2 gap-x-6 gap-y-1 font-mono text-sm">
        {codes.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ul>
      <Copyable label={t('twofa.copyAll')} value={codes.join('\n')} block />
      <Button className="w-fit" onClick={onDone}>
        {t('twofa.saved')}
      </Button>
    </div>
  )
}

function TurnOn({ onDone }: { onDone: () => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const setup = useMutation({ mutationFn: () => api<Secret>('POST', '/api/account/2fa/setup', { password }) })
  const enable = useMutation({
    mutationFn: () => api<Codes>('POST', '/api/account/2fa/enable', { code }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: key })
      toast(t('twofa.turnedOn'))
    },
    onError: () => setCode(''),
  })

  if (enable.data) return <RecoveryCodes codes={enable.data.recovery_codes} onDone={onDone} />

  if (!setup.data) {
    return (
      <form
        className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          setup.mutate()
        }}
      >
        <p className="text-muted-foreground text-sm">{t('twofa.step1')}</p>
        <ErrorAlert message={setup.isError ? errorMessage(t, setup.error) : ''} />
        <SecretField id="twofa-password" label={t('twofa.password')} autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
        <Button type="submit" className="w-fit" disabled={setup.isPending || !password}>
          {setup.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
          {t('twofa.continue')}
        </Button>
      </form>
    )
  }

  return (
    <form
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        enable.mutate()
      }}
    >
      <p className="text-muted-foreground text-sm">{t('twofa.step2')}</p>
      {/* The server draws the code from the otpauth address; it is an SVG of black squares only. */}
      <img
        src={`data:image/svg+xml;utf8,${encodeURIComponent(setup.data.qr_svg)}`}
        alt={t('twofa.qrAlt')}
        width={208}
        height={208}
        className="border bg-white p-1"
      />
      <Copyable label={t('twofa.manual')} value={setup.data.secret.replace(/(.{4})/g, '$1 ').trim()} />
      <ErrorAlert message={enable.isError ? errorMessage(t, enable.error) : ''} />
      <Field
        id="twofa-code"
        label={t('twofa.code')}
        hint={t('twofa.codeHint')}
        inputMode="numeric"
        autoComplete="one-time-code"
        maxLength={7}
        required
        value={code}
        onChange={(e) => setCode(e.target.value)}
      />
      <Button type="submit" className="w-fit" disabled={enable.isPending || code.replace(/\s/g, '').length !== 6}>
        {enable.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
        {t('twofa.confirm')}
      </Button>
    </form>
  )
}

/** Turning it off or making new recovery codes: the password and a code (or a recovery code). */
function Confirmed({ action, onDone }: { action: 'off' | 'codes'; onDone: () => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [recovery, setRecovery] = useState(false)
  const run = useMutation({
    mutationFn: () =>
      api<Partial<Codes>>('POST', action === 'off' ? '/api/account/2fa/disable' : '/api/account/2fa/recovery', {
        password,
        ...(recovery ? { recovery_code: code } : { code }),
      }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: key })
      if (action === 'off') {
        toast(t('twofa.turnedOff'))
        onDone()
      }
    },
    onError: () => setCode(''),
  })
  if (run.data?.recovery_codes) return <RecoveryCodes codes={run.data.recovery_codes} onDone={onDone} />
  return (
    <form
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        run.mutate()
      }}
    >
      <p className="text-muted-foreground text-sm">{action === 'off' ? t('twofa.offExplain') : t('twofa.codesExplain')}</p>
      <ErrorAlert message={run.isError ? errorMessage(t, run.error) : ''} />
      <SecretField id="twofa-confirm-password" label={t('twofa.password')} autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
      <Field
        key={recovery ? 'recovery' : 'code'}
        id="twofa-confirm-code"
        label={recovery ? t('login.recoveryCode') : t('twofa.code')}
        inputMode={recovery ? 'text' : 'numeric'}
        autoComplete={recovery ? 'off' : 'one-time-code'}
        maxLength={recovery ? 32 : 7}
        required
        value={code}
        onChange={(e) => setCode(e.target.value)}
      />
      <Button type="button" variant="link" className="h-auto w-fit p-0" onClick={() => (setRecovery((r) => !r), setCode(''))}>
        {recovery ? t('login.useApp') : t('login.useRecovery')}
      </Button>
      <Button type="submit" variant={action === 'off' ? 'destructive' : 'default'} className="w-fit" disabled={run.isPending || !password || !code}>
        {run.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
        {action === 'off' ? t('twofa.turnOff') : t('twofa.newCodes')}
      </Button>
    </form>
  )
}
