import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { ArrowDown, ArrowUp, Pencil, Plus, RefreshCw, ScrollText, Send } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { putQueryData } from '@/api/cache'
import type { MailLogPage, MailProvider, MailSettings, MailTestResult } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { isEmail, isSender } from '@/lib/email'
import { formatDateTime } from '@/lib/format'
import { sameValue } from '@/lib/merge'
import { cn } from '@/lib/utils'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { EmailTags } from '@/ui/email-tags'
import { ErrorAlert, Field, SecretField } from '@/ui/form'
import { GuideLink } from '@/ui/guide-link'
import { brand, MailOutcomeStatus } from '@/ui/mail'
import { Select } from '@/ui/select'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'
import { SavedWithOtherKey } from './KeyBackup'

const key = ['mail', 'settings'] as const
const other = (p: MailProvider): MailProvider => (p === 'smtp' ? 'resend' : 'smtp')

/** The body the API expects, from the stored settings with some of them changed. */
function payload(saved: MailSettings, change: Partial<MailSettings>, secret: { password?: string; api_key?: string } = {}) {
  const s = { ...saved, ...change }
  const plain = s.smtp.tls === 'none' // no sign-in without encryption
  return {
    version: saved.version ?? '',
    primary: s.primary,
    fallback_enabled: s.fallback_enabled,
    digest_enabled: s.digest_enabled,
    health_daily_enabled: s.health_daily_enabled,
    recipients: s.recipients,
    retention_days: s.retention_days,
    language: s.language,
    smtp: {
      host: s.smtp.host,
      port: s.smtp.port,
      username: plain ? '' : s.smtp.username,
      tls: s.smtp.tls,
      from: s.smtp.from,
      password: plain ? '' : (secret.password ?? ''),
    },
    resend: { from: s.resend.from, api_key: secret.api_key ?? '' },
  }
}

function useSaveMail() {
  const qc = useQueryClient()
  return async (body: ReturnType<typeof payload>) => {
    const data = await api<MailSettings>('PUT', '/api/mail/settings', body)
    putQueryData(qc, key, data)
    return data
  }
}

function mailState(s: MailSettings) {
  const { version: _v, smtp, resend, ...rest } = s
  const { configured: _sc, password_set: _sp, password_hint: _sh, ...smtpFields } = smtp
  const { configured: _rc, api_key_set: _ak, api_key_hint: _ah, ...resendFields } = resend
  return { ...rest, smtp: smtpFields, resend: resendFields }
}

function mailChanges(t: ReturnType<typeof useI18n>['t'], base: MailSettings, current: MailSettings): string[] {
  return objectChanges(t, mailState(base), mailState(current), {
    primary: t('mail.services'),
    fallback_enabled: t('mail.services'),
    digest_enabled: t('mail.digest'),
    health_daily_enabled: t('mail.health'),
    recipients: t('mail.recipients'),
    retention_days: t('audit.retention.days'),
    language: t('mail.language'),
    smtp: t('mail.services'),
    resend: t('mail.services'),
    host: t('mail.smtp.host'),
    port: t('mail.smtp.port'),
    username: t('mail.smtp.username'),
    tls: t('mail.smtp.tls'),
    from: t('mail.from'),
  })
}

/** Renewal reminders by e-mail: the services in their order, who gets them, and, once there can be
 * something to see, what happened. */
export function Mail({ firstSteps = false }: { firstSteps?: boolean }) {
  const { t } = useI18n()
  const settings = useQuery({ queryKey: key, queryFn: () => api<MailSettings>('GET', '/api/mail/settings') })
  if (settings.isPending) {
    return (
      <div className="grid gap-3" aria-busy="true">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-10 w-full" />
        ))}
      </div>
    )
  }
  if (settings.isError) {
    return (
      <div className="grid gap-3">
        <ErrorAlert message={errorMessage(t, settings.error)} />
        <Button variant="outline" className="w-fit" onClick={() => void settings.refetch()}>
          {t('common.retry')}
        </Button>
      </div>
    )
  }
  return (
    <>
      <Services saved={settings.data} />
      <Reminders saved={settings.data} />
      {!firstSteps && <LogSettings saved={settings.data} />}
    </>
  )
}

const services: MailProvider[] = ['smtp', 'resend']

/** The services that send, in their order; then those that are set up but switched off. */
function arrange(saved: MailSettings) {
  const active: MailProvider[] = saved.primary ? [saved.primary, ...(saved.fallback_enabled ? [other(saved.primary)] : [])] : []
  const rows = [...active, ...services.filter((p) => saved[p].configured && !active.includes(p))]
  return { active, rows, missing: services.filter((p) => !rows.includes(p)) }
}

/** What to store so that exactly these services send, in this order. */
const orderOf = (active: MailProvider[]): Partial<MailSettings> => ({ primary: active[0] ?? '', fallback_enabled: active.length > 1 })

/** One list: add a service, move it, switch it off, try it. The list is the sending order. */
function Services({ saved }: { saved: MailSettings }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const store = useSaveMail()
  const [editing, setEditing] = useState<MailProvider | null>(null)
  const [testing, setTesting] = useState<MailProvider | null>(null)
  const [removing, setRemoving] = useState<MailProvider | null>(null)
  const [conflict, setConflict] = useState<{ current: MailSettings; changes: string[]; next?: MailProvider[]; remove?: MailProvider } | null>(null)
  const { active, rows, missing } = arrange(saved)
  const reorder = useMutation({
    mutationFn: (v: { remote: MailSettings; next: MailProvider[] }) => store(payload(v.remote, orderOf(v.next))),
    onSuccess: () => setConflict(null),
    onError: (e, v) => {
      const cur = conflictCurrent<MailSettings>(e)
      if (cur) setConflict({ current: cur, changes: mailChanges(t, saved, cur), next: v.next })
      else toast(errorMessage(t, e), 'error')
    },
  })
  async function removeProvider(provider: MailProvider, remote: MailSettings) {
    setConflict(null)
    try {
      const data = await api<MailSettings>('DELETE', `/api/mail/services/${provider}`, { version: remote.version ?? '' })
      putQueryData(qc, key, data)
      toast(t('common.saved'))
    } catch (e) {
      const cur = conflictCurrent<MailSettings>(e)
      if (cur) setConflict({ current: cur, changes: mailChanges(t, saved, cur), remove: provider })
      else toast(errorMessage(t, e), 'error')
    }
  }
  const reload = () => {
    if (!conflict) return
    putQueryData(qc, key, conflict.current)
    reorder.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (!conflict) return
    if (conflict.remove) void removeProvider(conflict.remove, conflict.current)
    else if (conflict.next) reorder.mutate({ remote: conflict.current, next: conflict.next })
  }
  return (
    <SettingsCard title={t('mail.services')} description={t('mail.services.hint')}>
      <div className="mb-3 empty:hidden">
        <SavedWithOtherKey names={['mail.smtp.password', 'mail.resend.api_key']} />
      </div>
      {conflict && (
        <div className="mb-3">
          <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={reorder.isPending} />
        </div>
      )}
      {rows.length === 0 && <p className="text-muted-foreground mb-3 text-sm">{t('mail.services.empty')}</p>}
      {rows.length > 0 && (
        <ol aria-label={t('mail.services')} className="mb-3 grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2">
          {rows.map((p) => {
            const place = active.indexOf(p)
            const on = place >= 0
            return (
              <li key={p} aria-label={brand[p]} className={cn('grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3 border p-3', !on && 'bg-muted/40')}>
                <div className="flex min-w-0 items-start gap-3">
                  <span aria-hidden="true" className={cn('flex size-8 shrink-0 items-center justify-center text-sm font-semibold', on ? 'border text-foreground' : 'bg-muted text-muted-foreground')}>
                    {on ? place + 1 : '–'}
                  </span>
                  <span className="grid min-w-0 flex-1">
                    <span className="text-sm font-medium">{brand[p]}</span>
                    <span className="text-muted-foreground text-xs break-all">{p === 'smtp' ? `${saved.smtp.host}:${saved.smtp.port} · ${saved.smtp.from}` : saved.resend.from}</span>
                    <span className="text-xs">{!on ? t('mail.service.off') : place === 0 ? t('mail.service.first') : t('mail.service.next')}</span>
                  </span>
                  {on && active.length > 1 && (
                    <Button
                      size="icon"
                      variant="outline"
                      className="size-8"
                      disabled={reorder.isPending}
                      aria-label={t(place === 0 ? 'mail.service.down' : 'mail.service.up', { provider: brand[p] })}
                      title={t(place === 0 ? 'mail.service.down' : 'mail.service.up', { provider: brand[p] })}
                      onClick={() => reorder.mutate({ remote: saved, next: active.toReversed() })}
                    >
                      {place === 0 ? <ArrowDown aria-hidden="true" /> : <ArrowUp aria-hidden="true" />}
                    </Button>
                  )}
                </div>
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <Button size="sm" variant="outline" onClick={() => setEditing(p)}>
                    <Pencil aria-hidden="true" />
                    {t('mail.service.edit')}
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => setTesting(p)}>
                    <Send aria-hidden="true" />
                    {t('mail.test.send')}
                  </Button>
                  <Button size="sm" variant="ghost" disabled={reorder.isPending} onClick={() => reorder.mutate({ remote: saved, next: on ? active.filter((x) => x !== p) : [...active, p] })}>
                    {on ? t('mail.service.pause') : t('mail.service.use')}
                  </Button>
                  <Button size="sm" variant="ghost" className="text-destructive" onClick={() => setRemoving(p)}>
                    {t('mail.service.remove')}
                  </Button>
                </div>
              </li>
            )
          })}
        </ol>
      )}
      {missing.length > 0 && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant={rows.length ? 'outline' : 'default'}>
              <Plus aria-hidden="true" />
              {t('mail.service.add')}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start">
            {missing.map((p) => (
              <DropdownMenuItem key={p} onSelect={() => setEditing(p)}>
                {brand[p]}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      <StackableSheet open={!!editing} onOpenChange={(o) => !o && setEditing(null)} title={editing ? brand[editing] : ''} size="md">
        {editing && <ServiceForm key={editing} service={editing} saved={saved} onClose={() => setEditing(null)} />}
      </StackableSheet>
      <StackableSheet open={!!testing} onOpenChange={(o) => !o && setTesting(null)} title={t('mail.test.title', { provider: testing ? brand[testing] : '' })} size="md">
        {testing && <TestMail key={testing} service={testing} saved={saved} />}
      </StackableSheet>
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(null)}
        title={t('mail.service.removeTitle', { provider: removing ? brand[removing] : '' })}
        confirmLabel={t('mail.service.remove')}
        destructive
        description={<p>{t('mail.service.removeExplain')}</p>}
        onConfirm={async () => {
          if (removing) await removeProvider(removing, saved)
        }}
      />
    </SettingsCard>
  )
}

function ServiceForm({ service, saved, onClose }: { service: MailProvider; saved: MailSettings; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const store = useSaveMail()
  const [smtp, setSmtp] = useState(saved.smtp)
  const [resend, setResend] = useState(saved.resend)
  const [secret, setSecret] = useState('')
  const [checked, setChecked] = useState(false)
  const [left, setLeft] = useState(false)
  // What the server would refuse is shown at its field, once the form was tried or the field left.
  const from = service === 'smtp' ? smtp.from : resend.from
  const wrong = {
    from: isSender(from) ? '' : t('errors.mail.from_invalid'),
    host:
      service !== 'smtp'
        ? ''
        : !/^[\p{L}\p{N}.:-]+$/u.test(smtp.host)
          ? t('errors.mail.smtp_host_invalid')
          : smtp.tls === 'none' && !/^(localhost|127\.|\[?::1|.*\.localhost$)/.test(smtp.host)
            ? t('errors.mail.smtp_none_not_localhost')
            : '',
  }
  const qc = useQueryClient()
  const [conflict, setConflict] = useState<{ current: MailSettings; changes: string[] } | null>(null)
  const save = useMutation({
    mutationFn: (v: { remote: MailSettings; change: Partial<MailSettings>; secret: { password?: string; api_key?: string } }) =>
      store(payload(v.remote, v.change, v.secret)),
    onSuccess: () => {
      setConflict(null)
      toast(t('common.saved'))
      onClose()
    },
    onError: (e) => {
      const cur = conflictCurrent<MailSettings>(e)
      if (cur) setConflict({ current: cur, changes: mailChanges(t, saved, cur) })
    },
  })
  function submit(remote: MailSettings) {
    setConflict(null)
    const nextSmtp = sameValue(smtp, saved.smtp) ? remote.smtp : smtp
    const nextResend = sameValue(resend, saved.resend) ? remote.resend : resend
    const change: Partial<MailSettings> = {
      smtp: nextSmtp,
      resend: nextResend,
      // A new service joins at the end of the order; an existing one keeps its place.
      ...(remote[service].configured ? {} : orderOf([...arrange(remote).active, service])),
    }
    save.mutate({ remote, change, secret: service === 'smtp' ? { password: secret } : { api_key: secret } })
  }
  const reload = () => {
    if (!conflict) return
    putQueryData(qc, key, conflict.current)
    setSmtp(conflict.current.smtp)
    setResend(conflict.current.resend)
    setSecret('')
    save.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (conflict) submit(conflict.current)
  }
  return (
    <form
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        setChecked(true)
        if (!wrong.from && !wrong.host) submit(saved)
      }}
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <p className="text-muted-foreground min-w-0 flex-1 text-sm">{t(`mail.${service}.hint`)}</p>
        <GuideLink guide={service} />
      </div>
      {conflict ? (
        <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={save.isPending} />
      ) : (
        <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
      )}
      {service === 'smtp' ? (
        <SmtpFields smtp={smtp} change={(patch) => setSmtp({ ...smtp, ...patch })} password={secret} setPassword={setSecret} wrong={wrong} checked={checked} />
      ) : (
        <div className="grid gap-4">
          <SecretField
            id="resend-key"
            autoComplete="off"
            label={t('mail.resend.key')}
            hint={t('mail.secretHint')}
            stored={resend.api_key_set}
            storedHint={resend.api_key_hint}
            required={!resend.api_key_set}
            value={secret}
            onChange={(e) => setSecret(e.target.value)}
          />
          <Field
            id="resend-from"
            label={t('mail.from')}
            hint={t('mail.resend.fromHint')}
            placeholder={'ZeroStack <noreply@example.com>'}
            required
            value={resend.from}
            error={(checked || left) && resend.from ? wrong.from : ''}
            onBlur={() => setLeft(true)}
            onChange={(e) => setResend({ ...resend, from: e.target.value })}
            autoCapitalize="none"
            spellCheck={false}
          />
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={save.isPending}>
          {t('common.save')}
        </Button>
        <Button type="button" variant="ghost" onClick={onClose}>
          {t('common.cancel')}
        </Button>
      </div>
    </form>
  )
}

function SmtpFields({
  smtp,
  change,
  password,
  setPassword,
  wrong,
  checked,
}: {
  smtp: MailSettings['smtp']
  change: (patch: Partial<MailSettings['smtp']>) => void
  password: string
  setPassword: (v: string) => void
  wrong: { from: string; host: string }
  checked: boolean
}) {
  const { t } = useI18n()
  const [left, setLeft] = useState({ from: false, host: false })
  // The usual port follows the kind of encryption until another one is entered.
  const usual = { starttls: 587, tls: 465, none: 25 } as const
  return (
    <div className="grid gap-4">
      <div className="grid grid-cols-[minmax(0,1fr)_6rem] gap-3">
        <Field id="smtp-host" label={t('mail.smtp.host')} placeholder={'smtp.example.com'} required value={smtp.host} error={(checked || left.host) && smtp.host ? wrong.host : ''} onBlur={() => setLeft({ ...left, host: true })} onChange={(e) => change({ host: e.target.value.trim().replace(/^[a-z]+:\/\//i, '') })} autoCapitalize="none" spellCheck={false} />
        <Field id="smtp-port" type="number" inputMode="numeric" min={1} max={65535} label={t('mail.smtp.port')} required value={smtp.port || ''} onChange={(e) => change({ port: Number(e.target.value) })} />
      </div>
      <div className="grid gap-1.5">
        <Label htmlFor="smtp-tls">{t('mail.smtp.tls')}</Label>
        <Select
          id="smtp-tls"
          value={smtp.tls}
          options={[
            { value: 'starttls', label: t('mail.smtp.starttls') },
            { value: 'tls', label: t('mail.smtp.implicit') },
            { value: 'none', label: t('mail.smtp.none') },
          ]}
          onChange={(value) => {
            const tls = value as MailSettings['smtp']['tls']
            change({ tls, port: smtp.port === usual[smtp.tls] ? usual[tls] : smtp.port })
          }}
        />
      </div>
      {smtp.tls !== 'none' && (
        <>
          <Field id="smtp-user" label={t('mail.smtp.username')} autoComplete="off" value={smtp.username} onChange={(e) => change({ username: e.target.value })} autoCapitalize="none" spellCheck={false} />
          <SecretField
            id="smtp-password"
            autoComplete="off"
            label={t('mail.smtp.password')}
            hint={t('mail.secretHint')}
            stored={smtp.password_set}
            storedHint={smtp.password_hint}
            required={smtp.username !== '' && !smtp.password_set}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </>
      )}
      <Field id="smtp-from" label={t('mail.from')} placeholder={'ZeroStack <noreply@example.com>'} required value={smtp.from} error={(checked || left.from) && smtp.from ? wrong.from : ''} onBlur={() => setLeft({ ...left, from: true })} onChange={(e) => change({ from: e.target.value })} autoCapitalize="none" spellCheck={false} />
    </div>
  )
}

function TestMail({ service, saved }: { service: MailProvider; saved: MailSettings }) {
  const { t } = useI18n()
  const [to, setTo] = useState(saved.recipients[0] ?? '')
  const [checked, setChecked] = useState(false)
  const test = useMutation({ mutationFn: () => api<MailTestResult>('POST', '/api/mail/test', { service, recipient: to.trim() }) })
  const r = test.data
  return (
    <form
      className="grid gap-4"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        setChecked(true)
        if (isEmail(to.trim())) test.mutate()
      }}
    >
      <p className="text-muted-foreground text-sm">{t('mail.test.hint', { provider: brand[service] })}</p>
      <Field id="mail-test-to" type="email" label={t('mail.test.to')} required value={to} error={checked && !isEmail(to.trim()) ? (to.trim() ? t('errors.mail.invalid_recipient', { recipient: to.trim() }) : t('errors.mail.no_recipients')) : ''} onChange={(e) => setTo(e.target.value)} />
      <Button type="submit" className="w-fit" disabled={test.isPending} aria-busy={test.isPending || undefined}>
        {test.isPending ? <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" /> : <Send aria-hidden="true" />}
        {test.isPending ? t('mail.test.sending') : t('mail.test.go')}
      </Button>
      <ErrorAlert message={test.isError ? errorMessage(t, test.error) : ''} />
      {r && !test.isPending && <TestResult result={r} />}
    </form>
  )
}

const TEST_REASONS = ['unreachable', 'timeout', 'auth', 'recipient', 'rejected', 'unknown', 'config', 'transient'] as const

/** The human explanation of a test send, with the technical detail folded away. */
function TestResult({ result: r }: { result: MailTestResult }) {
  const { t } = useI18n()
  const reason = TEST_REASONS.includes(r.reason as (typeof TEST_REASONS)[number]) ? (r.reason as (typeof TEST_REASONS)[number]) : null
  return (
    <div role="status" className="grid gap-1 text-sm">
      <span>
        <Status kind={r.outcome === 'accepted' ? 'ok' : r.outcome === 'timeout' ? 'warn' : 'bad'}>{t(`mail.outcome.${r.outcome}`)}</Status>
      </span>
      {r.outcome === 'accepted' && <p className="text-muted-foreground text-xs">{t('mail.accepted.hint')}</p>}
      {reason && (
        <>
          <p className="font-medium">{t(`mail.test.reason.${reason}` as const)}</p>
          <p className="text-muted-foreground text-xs">{t(`mail.test.next.${reason}` as const)}</p>
        </>
      )}
      {r.error && (
        <details className="text-xs">
          <summary className="text-muted-foreground cursor-pointer select-none">{t('mail.test.details')}</summary>
          <code className="text-muted-foreground mt-1 block break-words">{r.error}</code>
        </details>
      )}
    </div>
  )
}

/** Who gets the reminders. Every change is stored at once, so nothing is lost by leaving. */
function Reminders({ saved }: { saved: MailSettings }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const store = useSaveMail()
  const [conflict, setConflict] = useState<{ current: MailSettings; changes: string[]; change: Partial<MailSettings> } | null>(null)
  const save = useMutation({
    mutationFn: (v: { remote: MailSettings; change: Partial<MailSettings> }) => store(payload(v.remote, v.change)),
    onSuccess: () => setConflict(null),
    onError: (e, v) => {
      const cur = conflictCurrent<MailSettings>(e)
      if (cur) setConflict({ current: cur, changes: mailChanges(t, saved, cur), change: v.change })
    },
  })
  const reload = () => {
    if (!conflict) return
    putQueryData(qc, key, conflict.current)
    save.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (conflict) save.mutate({ remote: conflict.current, change: conflict.change })
  }
  return (
    <SettingsCard title={t('mail.reminders')} description={t('mail.reminders.hint')}>
      <div className="grid max-w-xl min-w-0 grid-cols-[minmax(0,1fr)] gap-5">
        {conflict && (
          <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={save.isPending} />
        )}
        {saved.primary !== '' && saved.recipients.length === 0 && <p className="text-sm font-medium text-[var(--status-warn-fg)]">{t('mail.recipients.missing')}</p>}
        <EmailTags
          id="mail-recipients"
          label={t('mail.recipients')}
          hint={t('mail.recipients.hint')}
          max={20}
          value={saved.recipients}
          busy={save.isPending}
          onChange={(recipients) => save.mutateAsync({ remote: saved, change: { recipients } })}
        />
        <div className="grid gap-1.5">
          <Label htmlFor="mail-language">{t('mail.language')}</Label>
          <Select
            id="mail-language"
            className="w-fit"
            disabled={save.isPending}
            value={saved.language}
            onChange={(language) => save.mutate({ remote: saved, change: { language } })}
            options={[
              { value: 'auto', label: t('mail.language.auto') },
              { value: 'en', label: t('language.en') },
              { value: 'tr', label: t('language.tr') },
            ]}
          />
        </div>
        <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm">
          <input type="checkbox" className="accent-primary size-5 shrink-0" disabled={save.isPending} checked={saved.digest_enabled} onChange={(e) => save.mutate({ remote: saved, change: { digest_enabled: e.target.checked } })} />
          <span>
            {t('mail.digest')}
            <span className="text-muted-foreground block text-xs">{t('mail.digest.hint')}</span>
          </span>
        </label>
        <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm">
          <input type="checkbox" className="accent-primary size-5 shrink-0" disabled={save.isPending} checked={saved.health_daily_enabled} onChange={(e) => save.mutate({ remote: saved, change: { health_daily_enabled: e.target.checked } })} />
          <span>
            {t('mail.health')}
            <span className="text-muted-foreground block text-xs">{t('mail.health.hint')}</span>
          </span>
        </label>
        <ErrorAlert message={save.isError && !conflict ? errorMessage(t, save.error) : ''} />
      </div>
    </SettingsCard>
  )
}

const keepDays = [30, 90, 180, 365]

/** The log has its own page; here are only the last attempt and how long the log is kept. */
function LogSettings({ saved }: { saved: MailSettings }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const store = useSaveMail()
  const [shorter, setShorter] = useState<number | null>(null)
  const [conflict, setConflict] = useState<{ current: MailSettings; changes: string[]; days: number } | null>(null)
  const last = useQuery({ queryKey: ['mail', 'log', 'last'], queryFn: () => api<MailLogPage>('GET', '/api/mail/log?limit=1').then((r) => r.entries[0] ?? null) })
  const save = useMutation({
    mutationFn: (v: { remote: MailSettings; days: number }) => store(payload(v.remote, { retention_days: v.days })),
    onSuccess: () => setConflict(null),
    onError: (e, v) => {
      const cur = conflictCurrent<MailSettings>(e)
      if (cur) setConflict({ current: cur, changes: mailChanges(t, saved, cur), days: v.days })
    },
  })
  const options = [...new Set([...keepDays, saved.retention_days])].toSorted((a, b) => a - b)
  const reload = () => {
    if (!conflict) return
    putQueryData(qc, key, conflict.current)
    save.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (conflict) save.mutate({ remote: conflict.current, days: conflict.days })
  }
  return (
    <SettingsCard title={t('mail.log')} description={t('mail.log.settingsHint')}>
      <div className="grid max-w-xl min-w-0 grid-cols-[minmax(0,1fr)] gap-5">
        {conflict && (
          <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={save.isPending} />
        )}
        {last.data && (
          <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1 border p-3 text-sm">
            <span className="text-muted-foreground min-w-0 text-xs break-words">{t('mail.log.last', { time: formatDateTime(lang, last.data.started_at) })}</span>
            <span className="flex flex-wrap items-center justify-between gap-2">
              <span className="min-w-0 font-medium break-words">{last.data.subject}</span>
              <MailOutcomeStatus outcome={last.data.outcome} />
            </span>
          </div>
        )}
        {last.data === null && <p className="text-muted-foreground text-sm">{t('mail.log.empty')}</p>}
        <Button asChild variant="outline" className="w-fit">
          <Link to="/mail-log">
            <ScrollText aria-hidden="true" />
            {t('mail.log.open')}
          </Link>
        </Button>
        <div className="grid gap-1.5">
          <Label htmlFor="mail-retention">{t('audit.retention.days')}</Label>
          <Select
            id="mail-retention"
            className="w-fit"
            disabled={save.isPending}
            value={String(saved.retention_days)}
            onChange={(value) => {
              const days = Number(value)
              if (days < saved.retention_days) setShorter(days)
              else save.mutate({ remote: saved, days })
            }}
            options={options.map((d) => ({ value: String(d), label: t('audit.retention.daysOption', { count: d }) }))}
          />
        </div>
        <ErrorAlert message={save.isError && !conflict ? errorMessage(t, save.error) : ''} />
      </div>
      <ConfirmDialog
        open={shorter !== null}
        onOpenChange={(o) => !o && setShorter(null)}
        title={t('mail.log.shortenTitle')}
        confirmLabel={t('mail.log.shorten')}
        destructive
        description={<p>{t('mail.log.shortenExplain', { count: shorter ?? 0 })}</p>}
        onConfirm={() => save.mutateAsync({ remote: saved, days: shorter ?? saved.retention_days })}
      />
    </SettingsCard>
  )
}
