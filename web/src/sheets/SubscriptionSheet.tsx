import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { CalendarPlus, FileText, Power, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { putQueryData } from '@/api/cache'
import { keys, siteApi } from '@/api/hooks'
import type { Site, SiteNotifications } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { isEmail } from '@/lib/email'
import { formatDate, formatDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { DatePicker } from '@/ui/date-picker'
import { ConflictNotice } from '@/ui/conflict'
import { ErrorAlert, Field, Section } from '@/ui/form'
import { RenewalBadge, StateBadge, Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { useSheetNav } from '@/ui/nav'
import { DeleteDialog, ExtendDialog, StateDialog } from './ActionSheets'
import { useRefreshSite } from './common'

type Dialog = 'extend' | 'state' | 'delete' | null

/** The one place for the hosting period: renewal, dates, suspending and ending it. */
export function SubscriptionSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && onClose()} title={t('subscription.title')} size="md">
      {open && <Subscription site={site} />}
    </StackableSheet>
  )
}

function Subscription({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const [dialog, setDialog] = useState<Dialog>(null)
  const dialogProps = (name: Exclude<Dialog, null>) => ({ site, open: dialog === name, onOpenChange: (o: boolean) => setDialog(o ? name : null) })
  const active = site.state === 'active'
  const maintenance = site.state === 'maintenance'
  const { open } = useSheetNav()
  const total = (Date.parse(site.expires_on) - Date.parse(site.opens_on)) / 86_400_000
  const left = Math.max(0, site.days_left)
  const used = total > 0 ? Math.min(100, Math.max(0, 100 - (left / total) * 100)) : 100
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-7">
      <ExtendDialog {...dialogProps('extend')} />
      <StateDialog {...dialogProps('state')} />
      <DeleteDialog {...dialogProps('delete')} onNeedSuspend={() => setTimeout(() => setDialog('state'), 0)} />

      <div className="grid gap-4 rounded-xl border p-4">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0 flex-1">
            <p className="text-2xl font-semibold tracking-tight break-words">
              {site.days_left >= 0 ? t('subscription.daysLeft', { count: site.days_left }) : t('site.renewal.expired', { count: -site.days_left })}
            </p>
            <p className="text-muted-foreground text-sm">{t('subscription.until', { date: formatDate(lang, site.expires_on) })}</p>
          </div>
          <div className="flex shrink-0 flex-wrap justify-end gap-1.5">
            <StateBadge state={site.state} />
            {site.renewal !== 'ok' && <RenewalBadge site={site} />}
          </div>
        </div>
        <div>
          <div className="bg-muted h-2 overflow-hidden" aria-hidden="true">
            <div
              className={cn(
                'h-full',
                site.renewal === 'expired' ? 'bg-[var(--status-bad)]' : site.renewal === 'due_soon' ? 'bg-[var(--status-warn)]' : 'bg-primary',
              )}
              style={{ width: `${used}%` }}
            />
          </div>
          <div className="text-muted-foreground mt-1.5 flex justify-between text-xs">
            <span>{formatDate(lang, site.opens_on)}</span>
            <span>{formatDate(lang, site.expires_on)}</span>
          </div>
        </div>
        <Button className="w-fit max-sm:w-full" onClick={() => setDialog('extend')}>
          <CalendarPlus aria-hidden="true" />
          {t('site.extend')}
        </Button>
      </div>

      <Dates key={site.expires_on + site.opens_on} site={site} />

      <OwnerNotice key={site.id} site={site} />

      <Reminders site={site} />

      <Section title={t('subscription.status')}>
        <div className="divide-y border-y">
          <Action
            title={active ? t('site.suspend') : maintenance ? t('site.maintenance.end') : t('site.resume')}
            text={active ? t('site.suspend.desc') : maintenance ? t('site.maintenance.endDesc') : t('site.resume.desc')}
            button={
              <Button variant="outline" size="sm" className="max-sm:w-full" onClick={() => setDialog('state')}>
                <Power aria-hidden="true" />
                {active ? t('site.suspend') : maintenance ? t('site.maintenance.end') : t('site.resume')}
              </Button>
            }
          />
          <Action
            title={t('site.holding.title')}
            text={t('site.holding.tileDesc')}
            button={
              <Button variant="outline" size="sm" className="max-sm:w-full" onClick={() => open({ panel: 'holding' })}>
                <FileText aria-hidden="true" />
                {t('site.holding.open')}
              </Button>
            }
          />
          <Action
            title={t('site.delete')}
            text={t('site.delete.desc')}
            button={
              <Button variant="outline" size="sm" className="text-destructive max-sm:w-full" onClick={() => setDialog('delete')}>
                <Trash2 aria-hidden="true" />
                {t('site.delete')}
              </Button>
            }
          />
        </div>
      </Section>
    </div>
  )
}

/** Which reminders went out for the current end date. */
function Reminders({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const data = useQuery({
    queryKey: [...keys.site(site.id), 'notifications', site.expires_on],
    queryFn: () => api<SiteNotifications>('GET', `/api/sites/${site.id}/notifications`),
  })
  const events = (data.data?.events ?? []).filter((e) => e.period_expires_on === site.expires_on && e.state !== 'skipped')
  return (
    <Section title={t('reminders.title')}>
      <ErrorAlert message={data.isError ? errorMessage(t, data.error) : ''} />
      {data.isSuccess && events.length === 0 && (
        <p className="text-muted-foreground text-sm">
          {t('reminders.none')}{' '}
          <Link to="/settings/mail" className="text-primary font-medium underline-offset-4 hover:underline">
            {t('reminders.settings')}
          </Link>
        </p>
      )}
      {events.length > 0 && (
        <ul className="divide-y border-y">
          {events.map((e) => (
            <li key={e.id} className="grid gap-1 py-2.5 text-sm">
              <span className="flex flex-wrap items-center justify-between gap-2">
                {t(`reminders.${e.threshold}`)}
                <span className="text-muted-foreground text-xs">{formatDateTime(lang, e.created_at)}</span>
              </span>
              {e.state === 'digested' && <span className="text-muted-foreground text-xs">{t('reminders.digested')}</span>}
              {e.messages.map((m) => (
                <span key={m.id} className="text-muted-foreground flex flex-wrap items-center gap-2 text-xs break-all">
                  {m.recipient}
                  <Status kind={m.state === 'sent' ? 'ok' : m.state === 'failed' ? 'bad' : m.state === 'uncertain' ? 'warn' : 'info'}>{t(`reminders.state.${m.state}`)}</Status>
                </span>
              ))}
            </li>
          ))}
        </ul>
      )}
    </Section>
  )
}

function Action({ title, text, button }: { title: string; text: string; button: React.ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 py-3">
      <div className="min-w-0 flex-1 basis-48">
        <p className="text-sm font-medium">{title}</p>
        <p className="text-muted-foreground text-xs">{text}</p>
      </div>
      {button}
    </div>
  )
}

function Dates({ site }: { site: Site }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const refresh = useRefreshSite(site.id)
  const [opens, setOpens] = useState(site.opens_on)
  const [expires, setExpires] = useState(site.expires_on)
  const [conflict, setConflict] = useState<{ current: Site; changes: string[] } | null>(null)
  const save = useMutation({
    mutationFn: (v: { opens: string; expires: string; version: string }) =>
      siteApi.update(site.id, { opens_on: v.opens, expires_on: v.expires, details_version: v.version }),
    onSuccess: async () => {
      setConflict(null)
      await refresh()
      toast(t('common.saved'))
    },
  })
  const send = (nextOpens: string, nextExpires: string, version: string, base: { opens: string; expires: string }) => {
    setConflict(null)
    save.mutate(
      { opens: nextOpens, expires: nextExpires, version },
      {
        onError: (e) => {
          const cur = conflictCurrent<{ site: Site }>(e)
          if (cur?.site) {
            const current = cur.site
            setConflict({
              current,
              changes: objectChanges(
                t,
                { opens_on: base.opens, expires_on: base.expires },
                { opens_on: current.opens_on, expires_on: current.expires_on },
                { opens_on: t('sites.col.opens'), expires_on: t('sites.col.expires') },
              ),
            })
          }
        },
      },
    )
  }
  const reload = () => {
    if (!conflict) return
    putQueryData(qc, keys.site(site.id), conflict.current)
    setOpens(conflict.current.opens_on)
    setExpires(conflict.current.expires_on)
    save.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (!conflict) return
    const current = conflict.current
    send(opens, expires, current.details_version ?? '', { opens: current.opens_on, expires: current.expires_on })
  }
  const changed = opens !== site.opens_on || expires !== site.expires_on
  return (
    <Section title={t('subscription.dates')}>
      <form
        className="grid gap-3"
        onSubmit={(e) => {
          e.preventDefault()
          send(opens, expires, site.details_version ?? '', { opens: site.opens_on, expires: site.expires_on })
        }}
      >
        {conflict ? (
          <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={save.isPending} />
        ) : (
          <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
        )}
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="grid gap-1.5">
            <Label htmlFor="opens">{t('sites.col.opens')}</Label>
            <DatePicker id="opens" value={opens} onChange={setOpens} required />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="expires">{t('sites.col.expires')}</Label>
            <DatePicker id="expires" value={expires} onChange={setExpires} required />
          </div>
        </div>
        <Button type="submit" variant="outline" className="w-fit" disabled={(!changed && !conflict) || save.isPending}>
          {t('subscription.saveDates')}
        </Button>
      </form>
    </Section>
  )
}

function OwnerNotice({ site }: { site: Site }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const refresh = useRefreshSite(site.id)
  const [email, setEmail] = useState(site.owner_email ?? '')
  const [notice, setNotice] = useState(site.owner_notice ?? false)
  const [conflict, setConflict] = useState<{ current: Site; changes: string[] } | null>(null)
  const save = useMutation({
    mutationFn: (v: { email: string; notice: boolean; version: string }) =>
      siteApi.update(site.id, { owner_email: v.email, owner_notice: v.notice, details_version: v.version }),
    onSuccess: async () => {
      setConflict(null)
      await refresh()
      toast(t('common.saved'))
    },
  })
  const send = (nextEmail: string, nextNotice: boolean, version: string, base: { email: string; notice: boolean }) => {
    setConflict(null)
    save.mutate(
      { email: nextEmail.trim(), notice: nextNotice, version },
      {
        onError: (e) => {
          const cur = conflictCurrent<{ site: Site }>(e)
          if (cur?.site) {
            const current = cur.site
            setConflict({
              current,
              changes: objectChanges(
                t,
                { owner_email: base.email, owner_notice: base.notice },
                { owner_email: current.owner_email ?? '', owner_notice: current.owner_notice ?? false },
                { owner_email: t('subscription.ownerEmail'), owner_notice: t('subscription.ownerNotice') },
              ),
            })
          }
        },
      },
    )
  }
  const reload = () => {
    if (!conflict) return
    putQueryData(qc, keys.site(site.id), conflict.current)
    setEmail(conflict.current.owner_email ?? '')
    setNotice(conflict.current.owner_notice ?? false)
    save.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (!conflict) return
    const current = conflict.current
    send(email, notice, current.details_version ?? '', {
      email: current.owner_email ?? '',
      notice: current.owner_notice ?? false,
    })
  }
  const trimmed = email.trim()
  const error = trimmed !== '' && !isEmail(trimmed)
    ? t('errors.site.invalid_owner_email')
    : notice && trimmed === ''
      ? t('errors.site.owner_email_required')
      : ''
  const changed = trimmed !== (site.owner_email ?? '') || notice !== (site.owner_notice ?? false)
  return (
    <Section title={t('subscription.owner')}>
      <form
        className="grid gap-3"
        onSubmit={(e) => {
          e.preventDefault()
          if (error) return
          send(email, notice, site.details_version ?? '', { email: site.owner_email ?? '', notice: site.owner_notice ?? false })
        }}
      >
        {conflict ? (
          <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={save.isPending} />
        ) : (
          <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
        )}
        <Field
          id="owner-email"
          type="email"
          autoComplete="email"
          label={t('subscription.ownerEmail')}
          hint={t('subscription.ownerEmailHint')}
          error={error}
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          disabled={save.isPending}
        />
        <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm">
          <input
            type="checkbox"
            className="accent-primary mt-0.5 size-5 shrink-0"
            checked={notice}
            onChange={(e) => setNotice(e.target.checked)}
            disabled={save.isPending}
          />
          <span>
            {t('subscription.ownerNotice')}
            <span className="text-muted-foreground block text-xs">{t('subscription.ownerNoticeHint')}</span>
          </span>
        </label>
        <Button type="submit" variant="outline" className="w-fit max-sm:w-full" disabled={(!changed && !conflict) || save.isPending}>
          {t('subscription.saveOwner')}
        </Button>
      </form>
    </Section>
  )
}
