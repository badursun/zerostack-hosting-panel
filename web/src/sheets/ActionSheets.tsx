import { useQuery } from '@tanstack/react-query'
import { siteApi } from '@/api/hooks'
import type { Site } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { formatDate } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { useSheetNav } from '@/ui/nav'
import { useToast } from '@/ui/toast'
import { useRefreshSite } from './common'

type Props = { site: Site; open: boolean; onOpenChange: (open: boolean) => void }

function primaryOf(site: Site) {
  return site.domains.find((d) => d.primary)?.display ?? site.name
}

export function ExtendDialog({ site, open, onOpenChange }: Props) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const refresh = useRefreshSite(site.id)
  // The server computes the new date (calendar year, 29 Feb → 28 Feb) before anything changes.
  const preview = useQuery({ queryKey: ['extend', site.id, site.expires_on], queryFn: () => siteApi.extend(site.id, true), enabled: open })
  const ext = preview.data?.extension
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('site.extend')}
      confirmLabel={t('extend.confirm')}
      description={
        <>
          <p>{ext ? t('extend.explain', { from: formatDate(lang, ext.from), to: formatDate(lang, ext.to) }) : t('sheet.loading')}</p>
          <p>{t('extend.noBilling')}</p>
        </>
      }
      onConfirm={async () => {
        const r = await siteApi.extend(site.id, false)
        await refresh()
        toast(t('extend.done', { date: formatDate(lang, r.extension.to) }))
      }}
    />
  )
}

export function StateDialog({ site, open, onOpenChange }: Props) {
  const { t } = useI18n()
  const toast = useToast()
  const refresh = useRefreshSite(site.id)
  const suspending = site.state === 'active'
  const maintenance = site.state === 'maintenance'
  const action = suspending ? t('site.suspend') : maintenance ? t('site.maintenance.end') : t('site.resume')
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={action}
      confirmLabel={action}
      destructive={suspending}
      requireText={suspending ? primaryOf(site) : undefined}
      description={<p>{suspending ? t('state.suspendExplain') : maintenance ? t('state.maintenanceExplain') : t('state.resumeExplain')}</p>}
      onConfirm={async () => {
        await siteApi.setState(site.id, suspending ? 'suspended' : 'active')
        await refresh()
        toast(suspending ? t('state.suspended') : maintenance ? t('state.maintenanceEnded') : t('state.resumed'))
      }}
    />
  )
}

export function DeleteDialog({ site, open, onOpenChange, onNeedSuspend }: Props & { onNeedSuspend: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const { close } = useSheetNav()
  const refresh = useRefreshSite(site.id)
  const domain = primaryOf(site)
  if (site.state !== 'suspended') {
    return (
      <ConfirmDialog
        open={open}
        onOpenChange={onOpenChange}
        title={t('site.delete')}
        confirmLabel={t('site.suspend')}
        description={<p>{t('delete.suspendFirst')}</p>}
        onConfirm={async () => onNeedSuspend()}
      />
    )
  }
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('site.delete')}
      confirmLabel={t('site.delete')}
      destructive
      requireText={domain}
      alsoAccept={[site.name, site.domains.find((d) => d.primary)?.name ?? '']}
      description={<p>{t('delete.explain')}</p>}
      onConfirm={async () => {
        await siteApi.remove(site.id, domain)
        await refresh()
        toast(t('delete.done', { name: site.name }))
        close('site')
      }}
    />
  )
}
