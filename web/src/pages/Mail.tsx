import { useState } from 'react'
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, Pencil, Plus, Send } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import type { MailLogEntry, MailProvider, MailSettings, MailTestResult } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert, Field, Select } from '@/ui/form'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'

const key = ['mail', 'settings'] as const
const other = (p: MailProvider): MailProvider => (p === 'smtp' ? 'resend' : 'smtp')
const brand = { smtp: 'SMTP', resend: 'Resend' } as const

/** The body the API expects, from the stored settings with some of them changed. */
function payload(saved: MailSettings, change: Partial<MailSettings>, secret: { password?: string; api_key?: string } = {}) {
  const s = { ...saved, ...change }
  const plain = s.smtp.tls === 'none' // no sign-in without encryption
  return {
    primary: s.primary,
    fallback_enabled: s.fallback_enabled,
    digest_enabled: s.digest_enabled,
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
    qc.setQueryData(key, data)
    return data
  }
}

/** Renewal reminders by e-mail: the services in their order, who gets them, and what happened. */
export function Mail() {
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
      <MailLog />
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
  const { active, rows, missing } = arrange(saved)
  const reorder = useMutation({
    mutationFn: (next: MailProvider[]) => store(payload(saved, orderOf(next))),
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  return (
    <SettingsCard title={t('mail.services')} description={t('mail.services.hint')}>
      {rows.length === 0 && <p className="text-muted-foreground mb-3 text-sm">{t('mail.services.empty')}</p>}
      {rows.length > 0 && (
        <ol aria-label={t('mail.services')} className="mb-3 grid gap-2">
          {rows.map((p) => {
            const place = active.indexOf(p)
            const on = place >= 0
            return (
              <li key={p} aria-label={brand[p]} className={cn('grid gap-3 border p-3', !on && 'bg-muted/40')}>
                <div className="flex items-start gap-3">
                  <span aria-hidden="true" className={cn('flex size-8 shrink-0 items-center justify-center text-sm font-semibold', on ? 'bg-primary text-primary-foreground' : 'bg-muted text-muted-foreground')}>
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
                      onClick={() => reorder.mutate(active.toReversed())}
                    >
                      {place === 0 ? <ArrowDown aria-hidden="true" /> : <ArrowUp aria-hidden="true" />}
                    </Button>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Button size="sm" variant="outline" onClick={() => setEditing(p)}>
                    <Pencil aria-hidden="true" />
                    {t('mail.service.edit')}
                  </Button>
                  <Button size="sm" variant="outline" onClick={() => setTesting(p)}>
                    <Send aria-hidden="true" />
                    {t('mail.test.send')}
                  </Button>
                  <Button size="sm" variant="ghost" disabled={reorder.isPending} onClick={() => reorder.mutate(on ? active.filter((x) => x !== p) : [...active, p])}>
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
          qc.setQueryData(key, await api<MailSettings>('DELETE', `/api/mail/services/${removing}`))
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
  const save = useMutation({
    mutationFn: () =>
      store(
        payload(
          saved,
          // A new service joins at the end of the order; an existing one keeps its place.
          { smtp, resend, ...(saved[service].configured ? {} : orderOf([...arrange(saved).active, service])) },
          service === 'smtp' ? { password: secret } : { api_key: secret },
        ),
      ),
    onSuccess: () => {
      toast(t('common.saved'))
      onClose()
    },
  })
  return (
    <form
      className="grid gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate()
      }}
    >
      <p className="text-muted-foreground text-sm">{t(`mail.${service}.hint`)}</p>
      <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
      {service === 'smtp' ? (
        <SmtpFields smtp={smtp} change={(patch) => setSmtp({ ...smtp, ...patch })} password={secret} setPassword={setSecret} />
      ) : (
        <div className="grid gap-4">
          <Field
            id="resend-key"
            type="password"
            autoComplete="off"
            label={t('mail.resend.key')}
            hint={resend.api_key_set ? t('mail.secretKeep', { hint: resend.api_key_hint }) : t('mail.secretHint')}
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
}: {
  smtp: MailSettings['smtp']
  change: (patch: Partial<MailSettings['smtp']>) => void
  password: string
  setPassword: (v: string) => void
}) {
  const { t } = useI18n()
  // The usual port follows the kind of encryption until another one is entered.
  const usual = { starttls: 587, tls: 465, none: 25 } as const
  return (
    <div className="grid gap-4">
      <div className="grid grid-cols-[minmax(0,1fr)_6rem] gap-3">
        <Field id="smtp-host" label={t('mail.smtp.host')} placeholder={'smtp.example.com'} required value={smtp.host} onChange={(e) => change({ host: e.target.value })} autoCapitalize="none" spellCheck={false} />
        <Field id="smtp-port" type="number" inputMode="numeric" min={1} max={65535} label={t('mail.smtp.port')} required value={smtp.port || ''} onChange={(e) => change({ port: Number(e.target.value) })} />
      </div>
      <div className="grid gap-1.5">
        <Label htmlFor="smtp-tls">{t('mail.smtp.tls')}</Label>
        <Select
          id="smtp-tls"
          value={smtp.tls}
          onChange={(e) => {
            const tls = e.target.value as MailSettings['smtp']['tls']
            change({ tls, port: smtp.port === usual[smtp.tls] ? usual[tls] : smtp.port })
          }}
        >
          <option value="starttls">{t('mail.smtp.starttls')}</option>
          <option value="tls">{t('mail.smtp.implicit')}</option>
          <option value="none">{t('mail.smtp.none')}</option>
        </Select>
      </div>
      {smtp.tls !== 'none' && (
        <>
          <Field id="smtp-user" label={t('mail.smtp.username')} autoComplete="off" value={smtp.username} onChange={(e) => change({ username: e.target.value })} autoCapitalize="none" spellCheck={false} />
          <Field
            id="smtp-password"
            type="password"
            autoComplete="off"
            label={t('mail.smtp.password')}
            hint={smtp.password_set ? t('mail.secretKeep', { hint: smtp.password_hint }) : t('mail.secretHint')}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </>
      )}
      <Field id="smtp-from" label={t('mail.from')} placeholder={'ZeroStack <noreply@example.com>'} required value={smtp.from} onChange={(e) => change({ from: e.target.value })} autoCapitalize="none" spellCheck={false} />
    </div>
  )
}

function TestMail({ service, saved }: { service: MailProvider; saved: MailSettings }) {
  const { t } = useI18n()
  const [to, setTo] = useState(saved.recipients[0] ?? '')
  const test = useMutation({ mutationFn: () => api<MailTestResult>('POST', '/api/mail/test', { service, recipient: to }) })
  const r = test.data
  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        test.mutate()
      }}
    >
      <p className="text-muted-foreground text-sm">{t('mail.test.hint', { provider: brand[service] })}</p>
      <Field id="mail-test-to" type="email" label={t('mail.test.to')} required value={to} onChange={(e) => setTo(e.target.value)} />
      <Button type="submit" className="w-fit" disabled={test.isPending}>
        <Send aria-hidden="true" />
        {test.isPending ? t('mail.test.sending') : t('mail.test.go')}
      </Button>
      <ErrorAlert message={test.isError ? errorMessage(t, test.error) : ''} />
      {r && !test.isPending && (
        <div role="status" className="grid gap-1 text-sm">
          <span>
            <Status kind={r.outcome === 'accepted' ? 'ok' : r.outcome === 'timeout' ? 'warn' : 'bad'}>{t(`mail.outcome.${r.outcome}`)}</Status>
          </span>
          {r.outcome === 'accepted' && <p className="text-muted-foreground text-xs">{t('mail.accepted.hint')}</p>}
          {r.error && <p className="text-muted-foreground text-xs break-words">{r.error}</p>}
        </div>
      )}
    </form>
  )
}

/** Who gets the reminders. */
function Reminders({ saved }: { saved: MailSettings }) {
  const { t } = useI18n()
  const toast = useToast()
  const store = useSaveMail()
  const [recipients, setRecipients] = useState(saved.recipients.join('\n'))
  const [language, setLanguage] = useState(saved.language)
  const [digest, setDigest] = useState(saved.digest_enabled)
  const save = useMutation({
    mutationFn: () =>
      store(
        payload(saved, {
          recipients: recipients
            .split(/[\n,;]/)
            .map((r) => r.trim())
            .filter(Boolean),
          language,
          digest_enabled: digest,
        }),
      ),
    onSuccess: () => toast(t('common.saved')),
  })
  return (
    <SettingsCard title={t('mail.reminders')} description={t('mail.reminders.hint')}>
      <form
        className="grid max-w-md gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate()
        }}
      >
        {saved.primary !== '' && saved.recipients.length === 0 && <p className="text-sm font-medium text-[var(--status-warn-fg)]">{t('mail.recipients.missing')}</p>}
        <div className="grid gap-1.5">
          <Label htmlFor="mail-recipients">{t('mail.recipients')}</Label>
          <Textarea
            id="mail-recipients"
            rows={3}
            placeholder={'admin@example.com'}
            aria-describedby="mail-recipients-hint"
            value={recipients}
            onChange={(e) => setRecipients(e.target.value)}
            autoCapitalize="none"
            spellCheck={false}
          />
          <p id="mail-recipients-hint" className="text-muted-foreground text-xs">
            {t('mail.recipients.hint')}
          </p>
        </div>
        <div className="grid gap-1.5">
          <Label htmlFor="mail-language">{t('mail.language')}</Label>
          <Select id="mail-language" className="w-fit" value={language} onChange={(e) => setLanguage(e.target.value)}>
            <option value="auto">{t('mail.language.auto')}</option>
            <option value="en">{t('language.en')}</option>
            <option value="tr">{t('language.tr')}</option>
          </Select>
        </div>
        <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm">
          <input type="checkbox" className="accent-primary size-5 shrink-0" checked={digest} onChange={(e) => setDigest(e.target.checked)} />
          <span>
            {t('mail.digest')}
            <span className="text-muted-foreground block text-xs">{t('mail.digest.hint')}</span>
          </span>
        </label>
        <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
        <Button type="submit" className="w-fit" disabled={save.isPending}>
          {t('common.save')}
        </Button>
      </form>
    </SettingsCard>
  )
}

const PAGE = 20

function MailLog() {
  const { t, lang } = useI18n()
  const log = useInfiniteQuery({
    queryKey: ['mail', 'log'],
    initialPageParam: 0,
    queryFn: ({ pageParam }) => api<{ entries: MailLogEntry[] }>('GET', `/api/mail/log?limit=${PAGE}${pageParam ? `&before=${pageParam}` : ''}`).then((r) => r.entries),
    getNextPageParam: (last) => (last.length === PAGE ? last[last.length - 1]?.id : undefined),
  })
  const entries = log.data?.pages.flat() ?? []
  return (
    <SettingsCard title={t('mail.log')} description={t('mail.log.hint')}>
      <ErrorAlert message={log.isError ? errorMessage(t, log.error) : ''} />
      {log.isSuccess && entries.length === 0 && <p className="text-muted-foreground text-sm">{t('mail.log.empty')}</p>}
      {entries.length > 0 && (
        <ul className="divide-y border-y">
          {entries.map((e) => (
            <li key={e.id} className="grid min-w-0 gap-1 py-2.5 text-sm">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="min-w-0 font-medium break-words">{e.subject}</span>
                <Status kind={e.outcome === 'accepted' ? 'ok' : e.outcome === 'rejected' ? 'bad' : e.outcome ? 'warn' : 'info'}>
                  {e.outcome ? t(`mail.outcome.${e.outcome}`) : t('mail.outcome.sending')}
                </Status>
              </div>
              <span className="text-muted-foreground text-xs break-all">
                {formatDateTime(lang, e.started_at)} · {e.recipient} · {brand[e.provider]}
                {e.attempt_no > 1 && ` · ${t('mail.log.attempt', { count: e.attempt_no })}`}
              </span>
              {e.error && <span className="text-muted-foreground text-xs break-words">{e.error}</span>}
            </li>
          ))}
        </ul>
      )}
      {log.hasNextPage && (
        <Button variant="outline" size="sm" className="mt-3" disabled={log.isFetchingNextPage} onClick={() => void log.fetchNextPage()}>
          {t('common.more')}
        </Button>
      )}
    </SettingsCard>
  )
}
