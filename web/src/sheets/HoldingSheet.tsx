import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { Power } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, siteApi } from '@/api/hooks'
import type { HoldingPage, Site, SiteHolding } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { holdingPreviewMode } from '@/lib/holding'
import { ErrorAlert, Field, Section } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { StateBadge } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { HoldingPageFields, HoldingPreview } from './HoldingPageFields'
import { useRefreshSite } from './common'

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
  const [end, setEnd] = useState('')

  const savePage = useMutation({
    mutationFn: () => siteApi.setHolding(site.id, useDefault ? { use_default: true } : { use_default: false, page }),
    onSuccess: (r) => {
      setUseDefault(r.holding.use_default)
      setPage(r.holding.page)
      qc.setQueryData(keys.holding(site.id), r.holding)
      toast(t('site.holding.saved'))
    },
  })
  const startMaintenance = useMutation({
    mutationFn: () => {
      let until: string | undefined
      if (end.trim()) {
        const d = new Date(end)
        if (Number.isNaN(d.getTime())) return Promise.reject(new Error('invalid date'))
        until = d.toISOString()
      }
      return siteApi.setState(site.id, 'maintenance', until)
    },
    onSuccess: async () => {
      setEnd('')
      await refresh()
      toast(t('state.maintenanceStarted'))
    },
  })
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
        <ErrorAlert
          message={
            startMaintenance.isError
              ? errorMessage(t, startMaintenance.error)
              : endMaintenance.isError
                ? errorMessage(t, endMaintenance.error)
                : ''
          }
        />
        {site.state === 'active' && (
          <form
            className="grid gap-3"
            onSubmit={(e) => {
              e.preventDefault()
              startMaintenance.mutate()
            }}
          >
            <Field
              id="maintenance-until"
              type="datetime-local"
              label={t('site.maintenance.until')}
              hint={t('site.maintenance.untilHint')}
              value={end}
              onChange={(e) => setEnd(e.target.value)}
              disabled={startMaintenance.isPending}
            />
            <Button type="submit" className="w-fit max-sm:w-full" disabled={startMaintenance.isPending}>
              <Power aria-hidden="true" />
              {t('site.maintenance.start')}
            </Button>
          </form>
        )}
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
            savePage.mutate()
          }}
        >
          <ErrorAlert message={savePage.isError ? errorMessage(t, savePage.error) : ''} />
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
