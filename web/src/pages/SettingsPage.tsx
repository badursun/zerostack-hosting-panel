import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { api } from '@/api/client'
import { useSessions } from '@/api/hooks'
import { useSession } from '@/auth/session'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { ErrorAlert, Field, Select } from '@/ui/form'
import { PageHeader } from '@/ui/page'
import { ConfirmDialog } from '@/ui/confirm'
import { AppearanceCard } from '@/theme/AppearanceCard'
import { useToast } from '@/ui/toast'

export function SettingsPage() {
  const { t } = useI18n()
  return (
    <>
      <PageHeader title={t('settings.title')} description={t('settings.subtitle')} />
      <div className="grid max-w-3xl gap-4">
        <AppearanceCard />
        <PublicPages />
        <PasswordForm />
        <Sessions />
      </div>
    </>
  )
}

function SettingsCard({ title, description, action, children }: { title: string; description?: string; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {description && <CardDescription>{description}</CardDescription>}
        {action && <CardAction>{action}</CardAction>}
      </CardHeader>
      <CardContent>{children}</CardContent>
    </Card>
  )
}

function PublicPages() {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const settings = useQuery({ queryKey: ['settings'], queryFn: () => api<{ public_pages_language: string }>('GET', '/api/settings') })
  const save = useMutation({
    mutationFn: (v: string) => api('PUT', '/api/settings', { public_pages_language: v }),
    onSuccess: () => {
      toast(t('common.saved'))
      void qc.invalidateQueries({ queryKey: ['settings'] })
    },
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  return (
    <SettingsCard title={t('settings.publicPages')} description={t('settings.publicPages.hint')}>
      <Select
        aria-label={t('settings.publicPages')}
        className="w-fit"
        value={settings.data?.public_pages_language ?? 'en'}
        disabled={!settings.isSuccess || save.isPending}
        onChange={(e) => save.mutate(e.target.value)}
      >
        <option value="en">{t('language.en')}</option>
        <option value="tr">{t('language.tr')}</option>
        <option value="auto">{t('settings.publicPages.auto')}</option>
      </Select>
    </SettingsCard>
  )
}

function PasswordForm() {
  const { t } = useI18n()
  const toast = useToast()
  const { reload } = useSession()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [repeat, setRepeat] = useState('')
  const [error, setError] = useState('')
  const change = useMutation({
    mutationFn: () => api('POST', '/api/account/password', { current_password: current, new_password: next }),
    onSuccess: async () => {
      setCurrent('')
      setNext('')
      setRepeat('')
      setError('')
      await reload()
      toast(t('settings.password.changed'))
    },
    onError: (e) => setError(errorMessage(t, e)),
  })
  return (
    <SettingsCard title={t('settings.password')} description={t('settings.password.hint')}>
      <form
        className="grid max-w-md gap-3"
        onSubmit={(e) => {
          e.preventDefault()
          if (next !== repeat) {
            setError(t('setup.mismatch'))
            return
          }
          change.mutate()
        }}
      >
        <ErrorAlert message={error} />
        <Field id="current" type="password" autoComplete="current-password" label={t('settings.password.current')} required value={current} onChange={(e) => setCurrent(e.target.value)} />
        <Field id="next" type="password" autoComplete="new-password" minLength={12} label={t('settings.password.new')} hint={t('setup.passwordHint', { min: 12 })} required value={next} onChange={(e) => setNext(e.target.value)} />
        <Field id="repeat" type="password" autoComplete="new-password" label={t('setup.repeat')} required value={repeat} onChange={(e) => setRepeat(e.target.value)} />
        <div>
          <Button type="submit" disabled={change.isPending}>
            {t('settings.password.submit')}
          </Button>
        </div>
      </form>
    </SettingsCard>
  )
}

function Sessions() {
  const { t, lang } = useI18n()
  const toast = useToast()
  const sessions = useSessions()
  const qc = useQueryClient()
  const endOthers = useMutation({
    mutationFn: () => api<{ ended: number }>('DELETE', '/api/account/sessions'),
    onSuccess: (r) => {
      toast(t('settings.sessions.ended', { count: r.ended }))
      void qc.invalidateQueries({ queryKey: ['sessions'] })
    },
  })
  const others = (sessions.data ?? []).filter((s) => !s.current).length
  const [confirm, setConfirm] = useState(false)
  return (
    <SettingsCard
      title={t('settings.sessions')}
      description={t('settings.sessions.hint')}
      action={
        <Button variant="outline" size="sm" disabled={others === 0 || endOthers.isPending} onClick={() => setConfirm(true)}>
          {t('settings.sessions.endOthers')}
        </Button>
      }
    >
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t('settings.sessions.endOthers')}
        confirmLabel={t('settings.sessions.endOthers')}
        description={<p>{t('settings.sessions.endExplain', { count: others })}</p>}
        onConfirm={() => endOthers.mutateAsync()}
      />
      <ul className="divide-y rounded-lg border text-sm">
        {(sessions.data ?? []).map((s) => (
          <li key={s.created_at + s.ip} className="grid gap-0.5 px-3 py-2.5">
            <span className="truncate">{s.user_agent}</span>
            <span className="text-muted-foreground text-xs">
              {s.ip} · {t('settings.sessions.lastSeen', { time: formatDateTime(lang, s.last_seen) })}
              {s.current && ` · ${t('settings.sessions.current')}`}
            </span>
          </li>
        ))}
      </ul>
    </SettingsCard>
  )
}
