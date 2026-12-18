import { useState } from 'react'
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowDownUp, Send } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/api/client'
import type { MailLogEntry, MailProvider, MailSettings, MailTestResult } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { ErrorAlert, Field, Select } from '@/ui/form'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'

const key = ['mail', 'settings'] as const
const other = (p: MailProvider): MailProvider => (p === 'smtp' ? 'resend' : 'smtp')
const brand = { smtp: 'SMTP', resend: 'Resend' } as const

/** Renewal reminders by e-mail: which service sends, in which order, to whom, and what happened. */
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
      <MailForm saved={settings.data} />
      {settings.data.primary && <TestMail saved={settings.data} />}
      <MailLog />
    </>
  )
}

function MailForm({ saved }: { saved: MailSettings }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [form, setForm] = useState(saved)
  const [recipients, setRecipients] = useState(saved.recipients.join('\n'))
  const [password, setPassword] = useState('')
  const [apiKey, setApiKey] = useState('')
  const set = (patch: Partial<MailSettings>) => setForm({ ...form, ...patch })
  const first = form.primary
  const second = first && form.fallback_enabled ? other(first) : ''
  const plain = form.smtp.tls === 'none' // no sign-in without encryption
  const save = useMutation({
    mutationFn: () =>
      api<MailSettings>('PUT', '/api/mail/settings', {
        primary: first,
        fallback_enabled: second !== '',
        digest_enabled: form.digest_enabled,
        recipients: recipients.split(/[\n,;]/).map((r) => r.trim()).filter(Boolean),
        retention_days: form.retention_days,
        language: form.language,
        smtp: { host: form.smtp.host, port: form.smtp.port, username: plain ? '' : form.smtp.username, tls: form.smtp.tls, from: form.smtp.from, password: plain ? '' : password },
        resend: { from: form.resend.from, api_key: apiKey },
      }),
    onSuccess: (data) => {
      qc.setQueryData(key, data)
      // Keep what is in the form (something may have been changed meanwhile); only the state
      // of the stored secrets is new.
      setForm((f) => ({
        ...f,
        smtp: { ...f.smtp, password_set: data.smtp.password_set, password_hint: data.smtp.password_hint },
        resend: { ...f.resend, api_key_set: data.resend.api_key_set, api_key_hint: data.resend.api_key_hint },
      }))
      setPassword('')
      setApiKey('')
      toast(t('common.saved'))
    },
  })
  const uses = (p: MailProvider) => first === p || second === p
  return (
    <form
      className="contents"
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate()
      }}
    >
      <SettingsCard title={t('mail.order')} description={t('mail.order.hint')}>
        <div className="grid max-w-md gap-4">
          <div className="grid gap-1.5">
            <Label htmlFor="mail-first">{t('mail.first')}</Label>
            <Select id="mail-first" value={first} onChange={(e) => set({ primary: e.target.value as MailSettings['primary'], fallback_enabled: e.target.value !== '' && form.fallback_enabled })}>
              <option value="">{t('mail.off')}</option>
              <option value="smtp">{brand.smtp}</option>
              <option value="resend">{brand.resend}</option>
            </Select>
          </div>
          {first && (
            <div className="grid gap-1.5">
              <Label htmlFor="mail-second">{t('mail.second')}</Label>
              <Select id="mail-second" value={second} onChange={(e) => set({ fallback_enabled: e.target.value !== '' })}>
                <option value="">{t('mail.none')}</option>
                <option value={other(first)}>{brand[other(first)]}</option>
              </Select>
              <p className="text-muted-foreground text-xs">{t('mail.second.hint')}</p>
            </div>
          )}
          {first && second && (
            <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => set({ primary: other(first) })}>
              <ArrowDownUp aria-hidden="true" />
              {t('mail.swap')}
            </Button>
          )}
        </div>
      </SettingsCard>

      {uses('smtp') && <SmtpFields form={form} set={set} password={password} setPassword={setPassword} />}
      {uses('resend') && (
        <SettingsCard title={brand.resend} description={t('mail.resend.hint')}>
          <div className="grid max-w-md gap-4">
            <Field
              id="resend-key"
              type="password"
              autoComplete="off"
              label={t('mail.resend.key')}
              hint={form.resend.api_key_set ? t('mail.secretKeep', { hint: form.resend.api_key_hint }) : t('mail.secretHint')}
              required={!form.resend.api_key_set}
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
            />
            <Field
              id="resend-from"
              label={t('mail.from')}
              hint={t('mail.resend.fromHint')}
              placeholder={'ZeroStack <noreply@example.com>'}
              required
              value={form.resend.from}
              onChange={(e) => set({ resend: { ...form.resend, from: e.target.value } })}
              autoCapitalize="none"
              spellCheck={false}
            />
          </div>
        </SettingsCard>
      )}

      {first && (
        <SettingsCard title={t('mail.reminders')} description={t('mail.reminders.hint')}>
          <div className="grid max-w-md gap-4">
            <div className="grid gap-1.5">
              <Label htmlFor="mail-recipients">{t('mail.recipients')}</Label>
              <Textarea
                id="mail-recipients"
                rows={3}
                required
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
              <Select id="mail-language" className="w-fit" value={form.language} onChange={(e) => set({ language: e.target.value })}>
                <option value="auto">{t('mail.language.auto')}</option>
                <option value="en">{t('language.en')}</option>
                <option value="tr">{t('language.tr')}</option>
              </Select>
            </div>
            <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm">
              <input type="checkbox" className="accent-primary size-5 shrink-0" checked={form.digest_enabled} onChange={(e) => set({ digest_enabled: e.target.checked })} />
              <span>
                {t('mail.digest')}
                <span className="text-muted-foreground block text-xs">{t('mail.digest.hint')}</span>
              </span>
            </label>
          </div>
        </SettingsCard>
      )}
      <div className="grid gap-3 border-b pb-6 md:ps-[calc(13rem+2rem)]">
        <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
        <Button type="submit" className="w-fit" disabled={save.isPending}>
          {t('common.save')}
        </Button>
      </div>
    </form>
  )
}

function SmtpFields({
  form,
  set,
  password,
  setPassword,
}: {
  form: MailSettings
  set: (patch: Partial<MailSettings>) => void
  password: string
  setPassword: (v: string) => void
}) {
  const { t } = useI18n()
  const smtp = form.smtp
  const change = (patch: Partial<MailSettings['smtp']>) => set({ smtp: { ...smtp, ...patch } })
  // The usual port follows the kind of encryption until another one is entered.
  const usual = { starttls: 587, tls: 465, none: 25 } as const
  return (
    <SettingsCard title={brand.smtp} description={t('mail.smtp.hint')}>
      <div className="grid max-w-md gap-4">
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
    </SettingsCard>
  )
}

function TestMail({ saved }: { saved: MailSettings }) {
  const { t } = useI18n()
  const [to, setTo] = useState(saved.recipients[0] ?? '')
  const test = useMutation({ mutationFn: () => api<MailTestResult>('POST', '/api/mail/test', { recipient: to }) })
  const r = test.data
  return (
    <SettingsCard title={t('mail.test')} description={t('mail.test.hint', { provider: saved.primary ? brand[saved.primary] : '' })}>
      <form
        className="grid max-w-md gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          test.mutate()
        }}
      >
        <Field id="mail-test-to" type="email" label={t('mail.test.to')} required value={to} onChange={(e) => setTo(e.target.value)} />
        <Button type="submit" variant="outline" className="w-fit" disabled={test.isPending}>
          <Send aria-hidden="true" />
          {test.isPending ? t('mail.test.sending') : t('mail.test.send')}
        </Button>
        <ErrorAlert message={test.isError ? errorMessage(t, test.error) : ''} />
        {r && (
          <div role="status" className="grid gap-1 text-sm">
            <span>
              <Status kind={r.outcome === 'accepted' ? 'ok' : r.outcome === 'timeout' ? 'warn' : 'bad'}>{t(`mail.outcome.${r.outcome}`)}</Status>
            </span>
            {r.outcome === 'accepted' && <p className="text-muted-foreground text-xs">{t('mail.accepted.hint')}</p>}
            {r.error && <p className="text-muted-foreground text-xs break-words">{r.error}</p>}
          </div>
        )}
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
