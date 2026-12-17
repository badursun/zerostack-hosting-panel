import { StackableSheet } from '@/components/sheets'
import { useSite } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { useSheetNav } from '@/ui/nav'
import { DeleteSheet, ExtendSheet, StateSheet } from './ActionSheets'
import { DetailsSheet } from './DetailsSheet'
import { EditorSheet } from './EditorSheet'
import { FilesSheet } from './FilesSheet'
import { NewSiteSheet } from './NewSiteSheet'
import { RedirectsSheet } from './RedirectsSheet'
import { ReplaceSheet } from './ReplaceSheet'
import { SiteOverview } from './SiteOverview'

export const panels = ['details', 'files', 'replace', 'redirects', 'extend', 'state', 'delete'] as const
export type Panel = (typeof panels)[number]

/** Every sheet of the site workflow, driven by the URL (see ui/nav.ts). */
export function SiteSheets() {
  const { t } = useI18n()
  const { params, close } = useSheetNav()
  const siteId = params.get('site')
  const panel = params.get('panel') as Panel | null
  const file = params.get('file')
  const site = useSite(siteId)
  const s = site.data
  const primary = s?.domains.find((d) => d.primary)?.display

  return (
    <>
      <NewSiteSheet open={params.get('new') === '1'} onClose={() => close('new')} />
      <StackableSheet
        open={!!siteId}
        onOpenChange={(o) => !o && close('site')}
        title={s?.name ?? t('site.loading')}
        subtitle={primary}
        size="lg"
        loading={site.isPending && !!siteId}
        stackId="site"
      >
        {site.isError && <p className="text-destructive text-sm">{t('errors.site.not_found')}</p>}
        {s && <SiteOverview site={s} />}
      </StackableSheet>
      {s && (
        <>
          <DetailsSheet site={s} open={panel === 'details'} onClose={() => close('panel')} />
          <ExtendSheet site={s} open={panel === 'extend'} onClose={() => close('panel')} />
          <StateSheet site={s} open={panel === 'state'} onClose={() => close('panel')} />
          <DeleteSheet site={s} open={panel === 'delete'} onClose={() => close('panel')} />
          <RedirectsSheet site={s} open={panel === 'redirects'} onClose={() => close('panel')} />
          <ReplaceSheet site={s} open={panel === 'replace'} onClose={() => close('panel')} />
          <FilesSheet site={s} open={panel === 'files'} onClose={() => close('panel')} />
          <EditorSheet site={s} path={panel === 'files' ? file : null} onClose={() => close('file')} />
        </>
      )}
    </>
  )
}
