import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { Power, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { keys, siteApi } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { HoldingPage, Site, SiteHolding } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { formatDateTime } from '@/lib/format'
import { holdingPreviewMode } from '@/lib/holding'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { DatePicker } from '@/ui/date-picker'
import { ErrorAlert, Section } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Select } from '@/ui/select'
import { StateBadge } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { HoldingPageFields, HoldingPreview } from './HoldingPageFields'
import { useRefreshSite } from './common'

const times = Array.from({ length: 48 }, (_, i) => {
  const value = `${String(Math.floor(i / 2)).padStart(2, '0')}:${i % 2 ? '30' : '00'}`
  return { value, label: value }
})

/** A site's holding page (default or its own), a preview, and the maintenance switch with an
 * optional end. Suspending and resuming stay in Subscription. */
export function HoldingSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const query = useQuery({
    queryKey: keys.holding(site.id),
    queryFn: () => siteApi.holding(site.id).then((r) => r.holding),
    enabled: open,
  })
  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && onClose()}
      title={t('site.holding.title')}
      subtitle={site.name}
      size="lg"
      loading={open && query.isPending}
    >
      {open && query.isError && <ErrorAlert message={errorMessage(t, query.error)} />}
      {open && query.data && <HoldingBody site={site} holding={query.data} />}
    </StackableSheet>
  )
}

function HoldingBody({ site, holding }: { site: Site; holding: SiteHolding }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const refresh = useRefreshSite(site.id)
  const [useDefault, setUseDefault] = useState(holding.use_default)
  const [page, setPage] = useState<HoldingPage>(holding.page)
  // No day: until it is ended by hand.
  const [day, setDay] = useState('')
  const [time, setTime] = useState('18:00')
  const [starting, setStarting] = useState(false)
  const end = day ? new Date(`${day}T${time}`) : null
  const [past, setPast] = useState(false) // found when it is started, gone when the end is changed
  const [conflict, setConflict] = useState<{ current: SiteHolding; changes: string[] } | null>(null)

  const savePage = useMutation({
    mutationFn: (version: string) =>
      siteApi.setHolding(site.id, useDefault ? { use_default: true, version } : { use_default: false, page, version }),
    onSuccess: (r) => {
      setUseDefault(r.holding.use_default)
      setPage(r.holding.page)
      putQueryData(qc, keys.holding(site.id), r.holding)
      setConflict(null)
      toast(t('site.holding.saved'))
    },
    onError: (e) => {
      const cur = conflictCurrent<{ holding: SiteHolding }>(e)
      if (cur?.holding) {
        setConflict({
          current: cur.holding,
          changes: objectChanges(
            t,
            { use_default: holding.use_default, page: holding.page },
            { use_default: cur.holding.use_default, page: cur.holding.page },
            { use_default: t('site.holding.useDefault'), template: t('holding.template'), title: t('holding.title'), text: t('holding.text') },
          ),
        })
      }
    },
  })
  const reloadConflict = () => {
    if (!conflict) return
    putQueryData(qc, keys.holding(site.id), conflict.current)
    setUseDefault(conflict.current.use_default)
    setPage(conflict.current.page)
    savePage.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (conflict) savePage.mutate(conflict.current.version ?? '')
  }
  async function startMaintenance() {
    await siteApi.setState(site.id, 'maintenance', end?.toISOString())
    setDay('')
    await refresh()
    toast(t('state.maintenanceStarted'))
  }
  const endMaintenance = useMutation({
    mutationFn: () => siteApi.setState(site.id, 'active'),
    onSuccess: async () => {
      await refresh()
      toast(t('state.maintenanceEnded'))
    },
  })
  const shownPage = useDefault ? holding.default_page : page
  const mode = holdingPreviewMode(site.state)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-7">
      <div className="grid gap-4 rounded-xl border p-4">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0">
            <p className="text-sm font-medium">{t('site.maintenance.title')}</p>
            <p className="text-muted-foreground text-xs">{t('site.maintenance.desc')}</p>
          </div>
          <StateBadge state={site.state} />
        </div>
        <ErrorAlert message={endMaintenance.isError ? errorMessage(t, endMaintenance.error) : ''} />
        {site.state === 'active' && (
          <form
            className="grid gap-3"
            onSubmit={(e) => {
              e.preventDefault()
              const tooLate = end !== null && end.getTime() <= Date.now()
              setPast(tooLate)
              setStarting(!tooLate)
            }}
          >
            <div className="grid gap-1.5">
              <Label htmlFor="maintenance-day">{t('site.maintenance.until')}</Label>
              <div className="flex gap-2">
                <DatePicker id="maintenance-day" className="min-w-0 flex-1" value={day} onChange={(d) => (setDay(d), setPast(false))} aria-describedby="maintenance-hint" />
                {day && <Select className="w-28" aria-label={t('site.maintenance.time')} value={time} onChange={(v) => (setTime(v), setPast(false))} options={times} />}
                {day && (
                  <Button type="button" variant="ghost" size="icon" aria-label={t('site.maintenance.clear')} onClick={() => (setDay(''), setPast(false))}>
                    <X aria-hidden="true" />
                  </Button>
                )}
              </div>
              <p id="maintenance-hint" className={past ? 'text-destructive text-xs' : 'text-muted-foreground text-xs'}>
                {past ? t('errors.site.invalid_maintenance_until') : t('site.maintenance.untilHint')}
              </p>
            </div>
            {/* Secondary: the page's own primary action is saving the holding page. */}
            <Button type="submit" variant="outline" className="w-fit max-sm:w-full">
              <Power aria-hidden="true" />
              {t('site.maintenance.start')}
            </Button>
          </form>
        )}
        <ConfirmDialog
          open={starting}
          onOpenChange={setStarting}
          title={t('site.maintenance.start')}
          description={
            <>
              <p>{t('site.maintenance.startExplain')}</p>
              <p>{end ? t('site.maintenance.endsAt', { date: formatDateTime(lang, end.toISOString()) }) : t('site.maintenance.noEnd')}</p>
            </>
          }
          confirmLabel={t('site.maintenance.start')}
          onConfirm={startMaintenance}
        />
        {site.state === 'maintenance' && (
          <div className="grid gap-3">
            <p className="text-sm">
              {site.maintenance_until
                ? t('site.maintenance.endsAt', { date: formatDateTime(lang, site.maintenance_until) })
                : t('site.maintenance.noEnd')}
            </p>
            <Button
              type="button"
              variant="outline"
              className="w-fit max-sm:w-full"
              disabled={endMaintenance.isPending}
              onClick={() => endMaintenance.mutate()}
            >
              <Power aria-hidden="true" />
              {t('site.maintenance.end')}
            </Button>
          </div>
        )}
        {site.state === 'suspended' && <Notice>{t('site.maintenance.suspendedHint')}</Notice>}
      </div>

      <Section title={t('site.holding.page')}>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            setConflict(null)
            savePage.mutate(holding.version ?? '')
          }}
        >
          {conflict ? (
            <ConflictNotice changes={conflict.changes} onReload={reloadConflict} onApplyMine={applyMine} busy={savePage.isPending} />
          ) : (
            <ErrorAlert message={savePage.isError ? errorMessage(t, savePage.error) : ''} />
          )}
          <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm">
            <input
              type="checkbox"
              className="accent-primary mt-0.5 size-5 shrink-0"
              checked={useDefault}
              onChange={(e) => setUseDefault(e.target.checked)}
              disabled={savePage.isPending}
            />
            <span>
              {t('site.holding.useDefault')}
              <span className="text-muted-foreground block text-xs">{t('site.holding.useDefaultHint')}</span>
            </span>
          </label>
          {!useDefault && (
            <>
              <HoldingPageFields page={page} onChange={setPage} disabled={savePage.isPending} idPrefix="site-holding" />
              <p className="text-muted-foreground text-xs">
                {t('holding.contactNote')}{' '}
                <Link to="/settings/general" className="text-primary font-medium underline-offset-4 hover:underline">
                  {t('settings.holding.contactLink')}
                </Link>
              </p>
            </>
          )}
          <HoldingPreview page={shownPage} contact={holding.contact_details} state={mode} />
          <Button type="submit" className="w-fit max-sm:w-full" disabled={savePage.isPending}>
            {t('site.holding.save')}
          </Button>
        </form>
      </Section>
    </div>
  )
}
