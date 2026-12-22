import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { Inbox, Link2, Power, Send, ShieldCheck, SlidersHorizontal } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { formsApi, keys, siteApi, useSiteForms } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { Site, SiteForms } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { isEmail } from '@/lib/email'
import { mergeLocalOverRemote } from '@/lib/merge'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { EmailTags } from '@/ui/email-tags'
import { ErrorAlert, Field } from '@/ui/form'
import { GuideLink } from '@/ui/guide-link'
import { Notice } from '@/ui/notice'
import { Select } from '@/ui/select'
import { useToast } from '@/ui/toast'
import { ToolRow } from '@/ui/tool'
import { ConnectFormsSheet } from './ConnectFormsSheet'
import { FormMessagesSheet } from './FormMessagesSheet'
import { ManualFormsRow, ManualFormsSheet } from './ManualFormsSheet'
import { TurnstileSheet } from './TurnstileSheet'
import { useRefreshSite } from './common'

type Part = 'receive' | 'connect' | 'manual' | 'messages' | 'turnstile' | 'settings' | 'test'

/** One line about the forms of a site, for its tile. */
export function formsStateText(t: Translate, forms: SiteForms): string {
  if (forms.state === 'off') return t('forms.tile.off')
  if (forms.counts.failed > 0) return t('forms.tile.failed', { count: forms.counts.failed })
  if (forms.state === 'ready') return t('forms.tile.ready', { recipient: forms.recipients_effective.join(', ') })
  return t(`forms.tile.${forms.state}`)
}

/** What the forms of a site send: who gets it, the messages, and the tools around them. */
export function FormsSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const query = useSiteForms(site.id, open)
  const forms = query.data
  const plan = useQuery({ queryKey: ['forms-plan', site.id], queryFn: () => formsApi.plan(site.id), enabled: open, staleTime: 0, refetchOnWindowFocus: false })
  const manualProminent = plan.isSuccess && !(plan.data?.forms ?? []).some((f) => f.after !== '' || f.state === 'connected')
  const [part, setPart] = useState<Part | null>(null)
  const back = () => setPart(null)
  const close = () => {
    back()
    onClose()
  }
  const to = forms?.recipients_effective.join(', ') ?? ''
  const { failed = 0, quarantine = 0, sent_30d: sent = 0 } = forms?.counts ?? {}

  async function test() {
    const { status } = await formsApi.test(site.id)
    void qc.invalidateQueries({ queryKey: keys.forms(site.id) })
    if (status === 'sent') toast(t('forms.test.sent', { recipient: to }))
    else if (status === 'failed') toast(t('forms.test.failed'), 'error')
    else toast(t('forms.test.waiting'))
  }

  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && close()} title={t('forms.title')} subtitle={site.domains.find((d) => d.primary)?.display} size="lg" loading={open && query.isPending}>
      {query.isError && (
        <div className="grid gap-3">
          <ErrorAlert message={errorMessage(t, query.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void query.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      )}
      {forms && !query.isError && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
          {forms.turnstile_problem && (
            <Notice kind="bad">
              <p>{t(`forms.turnstile.problem.${forms.turnstile_problem}` as 'forms.turnstile.problem.invalid_secret')}</p>
            </Notice>
          )}
          {!forms.enabled && forms.settings.turnstile_site_key && (
            <Notice kind="warn">
              <p>{t('forms.turnstile.formsOff')}</p>
              <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => setPart('receive')}>
                <Power aria-hidden="true" />
                {t('forms.turnstile.formsOffAction')}
              </Button>
            </Notice>
          )}
          {forms.state !== 'off' && forms.state !== 'ready' && (
            <Notice kind="warn">
              <p>{t(`forms.notice.${forms.state}`)}</p>
              {forms.state === 'no_mail' && (
                <Link to="/settings/mail" className="w-fit font-medium underline underline-offset-4">
                  {t('forms.notice.no_mail.link')}
                </Link>
              )}
            </Notice>
          )}
          {manualProminent && <ManualFormsRow prominent onClick={() => setPart('manual')} />}
          <ToolRow
            icon={Power}
            tint="emerald"
            title={t('forms.receive.title')}
            description={forms.enabled && to ? to : t('forms.receive.desc')}
            state={forms.enabled ? { kind: 'ok', text: t('forms.receive.on') } : { kind: 'muted', text: t('forms.receive.off') }}
            onClick={() => setPart('receive')}
          />
          <ToolRow icon={Link2} tint="violet" title={t('forms.connect.title')} description={t('forms.connect.desc')} onClick={() => setPart('connect')} />
          {!manualProminent && <ManualFormsRow prominent={false} onClick={() => setPart('manual')} />}
          <ToolRow
            icon={Inbox}
            tint="blue"
            title={t('forms.messages.title')}
            description={t('forms.messages.desc')}
            state={
              failed > 0
                ? { kind: 'bad', text: t('forms.messages.failed', { count: failed }) }
                : quarantine > 0
                  ? { kind: 'warn', text: t('forms.messages.held', { count: quarantine }) }
                  : sent > 0
                    ? { kind: 'ok', text: t('forms.messages.sent', { count: sent }) }
                    : undefined
            }
            onClick={() => setPart('messages')}
          />
          <ToolRow
            icon={ShieldCheck}
            tint="amber"
            title={t('forms.turnstile.rowTitle')}
            description={t('forms.turnstile.rowDesc')}
            state={
              forms.turnstile_problem
                ? { kind: 'bad', text: t('forms.turnstile.rowProblem') }
                : forms.settings.turnstile_site_key
                  ? { kind: 'ok', text: t('forms.turnstile.rowOn') }
                  : { kind: 'muted', text: t('forms.turnstile.rowOff') }
            }
            onClick={() => setPart('turnstile')}
          />
          <ToolRow icon={SlidersHorizontal} tint="amber" title={t('forms.settings.title')} description={t('forms.settings.desc')} onClick={() => setPart('settings')} />
          <GuideLink guide="contact-form" className="ms-1" />
          <ToolRow
            icon={Send}
            tint="blue"
            title={t('forms.test.title')}
            description={t('forms.test.desc')}
            onClick={() => (forms.state === 'ready' ? setPart('test') : toast(t('errors.forms.not_ready'), 'error'))}
          />
          <ReceiveSheet site={site} forms={forms} open={open && part === 'receive'} onClose={back} />
          <ConnectFormsSheet site={site} open={open && part === 'connect'} onClose={back} />
          <ManualFormsSheet open={open && part === 'manual'} onClose={back} />
          <FormMessagesSheet site={site} forms={forms} open={open && part === 'messages'} onClose={back} />
          <TurnstileSheet site={site} forms={forms} open={open && part === 'turnstile'} onClose={back} onEnableForms={() => setPart('receive')} />
          <FormSettingsSheet site={site} forms={forms} open={open && part === 'settings'} onClose={back} />
          <ConfirmDialog
            open={open && part === 'test'}
            onOpenChange={(o) => !o && back()}
            title={t('forms.test.title')}
            description={<p className="break-words">{t('forms.test.confirm', { recipient: to })}</p>}
            confirmLabel={t('forms.message.send')}
            onConfirm={test}
          />
        </div>
      )}
    </StackableSheet>
  )
}

type PartProps = { site: Site; forms: SiteForms; open: boolean; onClose: () => void }

/** Saves and closes; what is wrong stays in the form. */
function useSave(site: Site, onClose: () => void) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const refresh = useRefreshSite(site.id)
  return useMutation({
    mutationFn: (save: () => Promise<SiteForms>) => save(),
    onSuccess: async (saved) => {
      putQueryData(qc, keys.forms(site.id), saved)
      await refresh()
      toast(t('common.saved'))
      onClose()
    },
  })
}

function SaveButton({ form, disabled }: { form: string; disabled: boolean }) {
  const { t } = useI18n()
  return (
    <Button type="submit" form={form} disabled={disabled}>
      {t('common.save')}
    </Button>
  )
}

function ReceiveSheet({ site, forms, open, onClose }: PartProps) {
  return open ? <Receive site={site} forms={forms} onClose={onClose} /> : null
}

function Receive({ site, forms, onClose }: Omit<PartProps, 'open'>) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const [enabled, setEnabled] = useState(forms.enabled)
  const [owner, setOwner] = useState(forms.owner_email)
  const [others, setOthers] = useState(forms.settings.recipients)
  const [conflict, setConflict] = useState<
    | { kind: 'forms'; current: SiteForms; changes: string[] }
    | { kind: 'site'; current: Site; changes: string[] }
    | null
  >(null)
  const save = useSave(site, onClose)
  const email = owner.trim()
  const wrong = email !== '' && !isEmail(email) ? t('errors.site.invalid_owner_email') : ''
  const changed = enabled !== forms.enabled || email !== forms.owner_email || others.join() !== forms.settings.recipients.join()
  const labels = formsFieldLabels(t)
  const siteLabels = {
    name: t('new.name'),
    opens_on: t('sites.col.opens'),
    expires_on: t('sites.col.expires'),
    owner_email: t('subscription.ownerEmail'),
    owner_notice: t('subscription.ownerNotice'),
    domains: t('domains.title'),
  }
  function merged(remote: SiteForms) {
    const base = { enabled: forms.enabled, owner_email: forms.owner_email, recipients: forms.settings.recipients }
    const local = { enabled, owner_email: email, recipients: others }
    const current = { enabled: remote.enabled, owner_email: remote.owner_email, recipients: remote.settings.recipients }
    return mergeLocalOverRemote(base, local, current)
  }
  function submit(remote: SiteForms, siteVersion = site.details_version ?? '') {
    setConflict(null)
    const next = merged(remote)
    const updateOwner = next.owner_email !== remote.owner_email
    save.mutate(
      async () => {
        if (updateOwner) await siteApi.update(site.id, { owner_email: next.owner_email, details_version: siteVersion })
        return formsApi.save(
          site.id,
          { enabled: next.enabled, settings: { ...editable(remote), recipients: next.recipients } },
          remote.version ?? '',
        )
      },
      {
        onError: (e) => {
          const curForms = conflictCurrent<SiteForms>(e)
          if (curForms) {
            setConflict({
              kind: 'forms',
              current: curForms,
              changes: objectChanges(t, formsSnapshot(forms), formsSnapshot(curForms), labels),
            })
            return
          }
          const curSite = conflictCurrent<{ site: Site }>(e)
          if (curSite?.site) {
            setConflict({
              kind: 'site',
              current: curSite.site,
              changes: objectChanges(t, siteDetailsSnapshot(site), siteDetailsSnapshot(curSite.site), siteLabels),
            })
          }
        },
      },
    )
  }
  const reload = () => {
    if (!conflict) return
    if (conflict.kind === 'forms') {
      const cur = conflict.current
      putQueryData(qc, keys.forms(site.id), cur)
      setEnabled(cur.enabled)
      setOwner(cur.owner_email)
      setOthers(cur.settings.recipients)
    } else {
      putQueryData(qc, keys.site(site.id), conflict.current)
      setOwner(conflict.current.owner_email ?? '')
      void qc.invalidateQueries({ queryKey: keys.forms(site.id) })
    }
    save.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (!conflict) return
    if (conflict.kind === 'forms') submit(conflict.current)
    else submit(forms, conflict.current.details_version ?? '')
  }
  return (
    <StackableSheet open onOpenChange={(o) => !o && onClose()} title={t('forms.receive.title')} size="md" busy={save.isPending} footer={<SaveButton form="forms-receive" disabled={(!changed && !conflict) || !!wrong || save.isPending} />}>
      <form
        id="forms-receive"
        className="grid gap-6"
        onSubmit={(e) => {
          e.preventDefault()
          if (wrong || (!changed && !conflict)) return
          submit(forms)
        }}
      >
        {conflict ? (
          <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={save.isPending} />
        ) : (
          <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
        )}
        <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm">
          <input type="checkbox" className="accent-primary mt-0.5 size-5 shrink-0" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
          <span>
            {t('forms.receive.switch')}
            <span className="text-muted-foreground block text-xs">{t('forms.receive.switchHint')}</span>
          </span>
        </label>
        <Field id="forms-owner" type="email" autoComplete="off" label={t('forms.receive.owner')} value={owner} error={wrong} onChange={(e) => setOwner(e.target.value)} />
        <EmailTags
          id="forms-recipients"
          label={t('forms.receive.others')}
          hint={t('forms.receive.othersHint')}
          max={5}
          value={others}
          onChange={(next) => {
            setOthers(next)
            return Promise.resolve()
          }}
        />
      </form>
    </StackableSheet>
  )
}

/** The settings as the server takes them: the secret is never sent back. */
function editable({ settings }: SiteForms) {
  const { turnstile_secret_set: _, ...rest } = settings
  return rest
}

function formsFieldLabels(t: Translate): Record<string, string> {
  return {
    enabled: t('forms.receive.switch'),
    owner_email: t('forms.receive.owner'),
    recipients: t('forms.receive.others'),
    subject: t('forms.settings.subject'),
    thanks_path: t('forms.settings.thanks'),
    retention_days: t('forms.settings.retention'),
    mails_per_hour: t('forms.settings.perHour'),
    turnstile_site_key: t('forms.turnstile.rowTitle'),
  }
}

function formsSnapshot(f: SiteForms) {
  const { turnstile_secret_set: _, ...settings } = f.settings
  return { enabled: f.enabled, owner_email: f.owner_email, ...settings }
}

function siteDetailsSnapshot(s: Site) {
  return {
    name: s.name,
    opens_on: s.opens_on,
    expires_on: s.expires_on,
    owner_email: s.owner_email ?? '',
    owner_notice: s.owner_notice ?? false,
    domains: s.domains.map((d) => ({ name: d.name, primary: d.primary, redirect: d.redirect })),
  }
}

/** The stored English default: an unchanged subject follows the e-mail language on the server. */
const DEFAULT_SUBJECT = 'New message from {site}'

function FormSettingsSheet({ site, forms, open, onClose }: PartProps) {
  return open ? <FormSettings site={site} forms={forms} onClose={onClose} /> : null
}

function FormSettings({ site, forms, onClose }: Omit<PartProps, 'open'>) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const old = forms.settings
  const oldSubject = old.subject === '' || old.subject === DEFAULT_SUBJECT ? '' : old.subject
  const [subject, setSubject] = useState(oldSubject)
  const [thanks, setThanks] = useState(old.thanks_path)
  const [retention, setRetention] = useState(String(old.retention_days))
  const [perHour, setPerHour] = useState(String(old.mails_per_hour))
  const [conflict, setConflict] = useState<{ current: SiteForms; changes: string[] } | null>(null)
  const save = useSave(site, onClose)
  const number = /^\d{1,2}$/.test(perHour.trim()) ? Number(perHour) : 0
  const wrongNumber = number < 1 || number > 60 ? t('errors.forms.invalid_mails_per_hour') : ''
  const path = thanks.trim()
  const wrongPath = path !== '' && (!path.startsWith('/') || path.startsWith('//') || path.includes('\\')) ? t('errors.forms.invalid_thanks_path') : ''
  const changed = subject.trim() !== oldSubject || path !== old.thanks_path || Number(retention) !== old.retention_days || number !== old.mails_per_hour
  const ok = changed && !wrongNumber && !wrongPath
  const labels = formsFieldLabels(t)
  function localSettings(): ReturnType<typeof editable> {
    return { ...editable(forms), subject: subject.trim(), thanks_path: path, retention_days: Number(retention), mails_per_hour: number }
  }
  function submit(remote: SiteForms) {
    setConflict(null)
    const merged = mergeLocalOverRemote(editable(forms), localSettings(), editable(remote))
    save.mutate(
      () => formsApi.save(site.id, { settings: merged }, remote.version ?? ''),
      {
        onError: (e) => {
          const cur = conflictCurrent<SiteForms>(e)
          if (cur) {
            setConflict({
              current: cur,
              changes: objectChanges(t, formsSnapshot(forms), formsSnapshot(cur), labels),
            })
          }
        },
      },
    )
  }
  const reload = () => {
    if (!conflict) return
    const cur = conflict.current
    putQueryData(qc, keys.forms(site.id), cur)
    const s = cur.settings
    setSubject(s.subject === '' || s.subject === DEFAULT_SUBJECT ? '' : s.subject)
    setThanks(s.thanks_path)
    setRetention(String(s.retention_days))
    setPerHour(String(s.mails_per_hour))
    save.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (conflict) submit(conflict.current)
  }
  return (
    <StackableSheet open onOpenChange={(o) => !o && onClose()} title={t('forms.settings.title')} size="md" busy={save.isPending} footer={<SaveButton form="forms-settings" disabled={(!ok && !conflict) || save.isPending} />}>
      <form
        id="forms-settings"
        className="grid gap-6"
        onSubmit={(e) => {
          e.preventDefault()
          if (!ok && !conflict) return
          submit(forms)
        }}
      >
        {conflict ? (
          <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={save.isPending} />
        ) : (
          <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
        )}
        <Field
          id="forms-subject"
          label={t('forms.settings.subject')}
          hint={t('forms.settings.subjectHint', { site: '{site}' })}
          placeholder={t('forms.settings.subjectDefault', { site: '{site}' })}
          maxLength={200}
          value={subject}
          onChange={(e) => setSubject(e.target.value)}
        />
        <Field
          id="forms-thanks"
          label={t('forms.settings.thanks')}
          hint={t('forms.settings.thanksHint')}
          error={wrongPath}
          maxLength={500}
          autoCapitalize="none"
          spellCheck={false}
          value={thanks}
          onChange={(e) => setThanks(e.target.value)}
        />
        <div className="grid gap-1.5">
          <Label htmlFor="forms-retention">{t('forms.settings.retention')}</Label>
          <Select
            id="forms-retention"
            value={retention}
            onChange={setRetention}
            options={[0, 7, 30, 90].map((d) => ({ value: String(d), label: d ? t('forms.settings.retention.days', { count: d }) : t('forms.settings.retention.0') }))}
          />
        </div>
        <Field id="forms-per-hour" inputMode="numeric" label={t('forms.settings.perHour')} hint={t('forms.settings.perHourHint')} error={wrongNumber} value={perHour} onChange={(e) => setPerHour(e.target.value)} />
      </form>
    </StackableSheet>
  )
}
