import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { CalendarPlus, Power, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { siteApi } from '@/api/hooks'
import type { Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { ErrorAlert, Field, Section } from '@/ui/form'
import { RenewalBadge, StateBadge } from '@/ui/status'
import { useToast } from '@/ui/toast'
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
          <div className="bg-muted h-2 overflow-hidden rounded-full" aria-hidden="true">
            <div
              className={cn(
                'h-full rounded-full',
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

      <Section title={t('subscription.status')}>
        <Action
          title={active ? t('site.suspend') : t('site.resume')}
          text={active ? t('site.suspend.desc') : t('site.resume.desc')}
          button={
            <Button variant="outline" size="sm" className="max-sm:w-full" onClick={() => setDialog('state')}>
              <Power aria-hidden="true" />
              {active ? t('site.suspend') : t('site.resume')}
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
      </Section>
    </div>
  )
}

function Action({ title, text, button }: { title: string; text: string; button: React.ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border p-4">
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
  const refresh = useRefreshSite(site.id)
  const [opens, setOpens] = useState(site.opens_on)
  const [expires, setExpires] = useState(site.expires_on)
  const save = useMutation({
    mutationFn: () => siteApi.update(site.id, { opens_on: opens, expires_on: expires }),
    onSuccess: async () => {
      await refresh()
      toast(t('common.saved'))
    },
  })
  const changed = opens !== site.opens_on || expires !== site.expires_on
  return (
    <Section title={t('subscription.dates')}>
      <form
        className="grid gap-3"
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate()
        }}
      >
        <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
        <div className="grid gap-3 sm:grid-cols-2">
          <Field id="opens" type="date" label={t('sites.col.opens')} required value={opens} onChange={(e) => setOpens(e.target.value)} />
          <Field id="expires" type="date" label={t('sites.col.expires')} required value={expires} onChange={(e) => setExpires(e.target.value)} />
        </div>
        <Button type="submit" variant="outline" className="w-fit" disabled={!changed || save.isPending}>
          {t('subscription.saveDates')}
        </Button>
      </form>
    </Section>
  )
}
