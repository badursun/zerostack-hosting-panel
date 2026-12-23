import {
  CalendarClock,
  ExternalLink,
  Eye,
  FileCode2,
  FileText,
  FolderOpen,
  GitBranch,
  Globe,
  History,
  Mail,
  MoreHorizontal,
  Pencil,
  Repeat2,
  Upload,
} from 'lucide-react'
import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { keys, siteApi, useSiteForms } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import { errorMessage } from '@/i18n/errors'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { useToast } from '@/ui/toast'
import type { Site, SiteForms } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { formatDate } from '@/lib/format'
import { useSheetNav } from '@/ui/nav'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { Field } from '@/ui/form'
import { ToolCell, ToolGrid, type CellValueKind } from '@/ui/tool-grid'
import { useRefreshSite } from './common'
import { formsStateText } from './FormsSheet'
import { PerformanceSummary } from './PerformanceSummary'
import { CloudflareShortcuts } from './CloudflareShortcuts'
import { SiteThumbnail } from './SiteThumbnail'
import { StatusText, domainStatus } from '@/ui/status'
import { dnsKind } from '@/lib/domain-state'

type Translate = ReturnType<typeof useI18n>['t']
const stateKey = { active: 'site.state.active', suspended: 'site.state.suspended', maintenance: 'site.state.maintenance' } as const
type Value = { value?: string; valueKind?: CellValueKind }

/** The subscription's one live value: days left, in colour only when renewal is near or past.
 * Values stay short so a cell's title is never cut; the rest is in the hint. */
function renewalValue(t: Translate, site: Site): Value {
  if (site.renewal === 'expired') return { value: t('site.value.expired'), valueKind: 'bad' }
  if (site.renewal === 'due_soon') return { value: t('site.renewal.dueSoon', { count: site.days_left }), valueKind: 'warn' }
  return { value: t('site.value.daysLeft', { count: site.days_left }) }
}

/** The forms' one live value: undelivered messages first, then what was sent, else the state. */
function formsValue(t: Translate, forms: SiteForms | undefined): Value {
  if (!forms) return {}
  if (forms.state === 'off') return { value: t('forms.tile.off') }
  if (forms.counts.failed > 0) return { value: t('site.value.failed', { count: forms.counts.failed }), valueKind: 'bad' }
  if (forms.state === 'ready') return { value: t('site.value.sentShort', { count: forms.counts.sent_30d }) }
  return { value: t('site.value.notSetUp'), valueKind: 'warn' }
}

/** The forms' hint: where messages go, or why they do not, and the month's count. */
function formsHint(t: Translate, forms: SiteForms | undefined): string {
  if (!forms) return t('forms.messages.desc')
  if (forms.counts.failed > 0) return t('forms.tile.failed', { count: forms.counts.failed })
  if (forms.state === 'ready') return `${formsStateText(t, forms)} · ${t('site.value.sent', { count: forms.counts.sent_30d })}`
  return forms.state === 'off' ? t('forms.messages.desc') : formsStateText(t, forms)
}

/** The site sheet's summary (ADR-0026): what it looks like and how it is, one primary action,
 * then every tool in a plain grid. */
export function SiteOverview({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const { open } = useSheetNav()
  const toast = useToast()
  const [renaming, setRenaming] = useState(false)
  const forms = useSiteForms(site.id).data
  const primary = site.domains.find((d) => d.primary)
  const domain = primary ? domainStatus(primary) : null
  const go = (panel: string, extra: Record<string, string> = {}) => open({ panel, ...extra })
  // Open the tab synchronously (popup blockers), then send it to the signed preview link.
  async function openPreview() {
    const tab = window.open('about:blank', '_blank')
    try {
      const { url } = await siteApi.previewLink(site.id)
      if (tab) {
        tab.opener = null
        tab.location.href = url
        // Previews share one origin: opening this one resets the other preview tabs.
        toast(t('site.previewOpened'))
      } else window.location.assign(url)
    } catch (e) {
      tab?.close()
      toast(errorMessage(t, e), 'error')
    }
  }

  const state = site.state === 'active' ? 'ok' : 'muted'

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-8">
      <RenameDialog site={site} open={renaming} onOpenChange={setRenaming} />
      {/* What the site looks like and how it is; its name and address are the sheet's title. */}
      <div className="grid items-start gap-5 sm:grid-cols-[minmax(0,10rem)_minmax(0,1fr)]">
        <div>
          <SiteThumbnail site={site} onOpen={() => void openPreview()} />
        </div>
        <div className="grid min-w-0 gap-3.5">
          <div className="flex min-w-0 flex-wrap gap-x-4 gap-y-1">
            <StatusText kind={state}>{t(stateKey[site.state])}</StatusText>
            {domain && <StatusText kind={domain.kind}>{t(domain.key)}</StatusText>}
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            {primary && (
              <Button asChild size="sm" variant={dnsKind(primary) === 'bad' ? 'outline' : 'default'}>
                <a href={`https://${primary.name}/`} target="_blank" rel="noopener noreferrer">
                  <ExternalLink aria-hidden="true" />
                  {t('site.visit')}
                </a>
              </Button>
            )}
            <Button size="sm" variant="ghost" onClick={() => void openPreview()}>
              <Eye aria-hidden="true" />
              {t('site.preview')}
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" className="pointer-fine:size-8" aria-label={t('site.more')}>
                  <MoreHorizontal aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start">
                <DropdownMenuItem onSelect={() => setRenaming(true)}>
                  <Pencil />
                  {t('site.rename')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>
      </div>

      <CloudflareShortcuts site={site} />

      <ToolGrid title={t('site.group.hosting')}>
        <ToolCell
          icon={Globe}
          title={t('domains.title')}
          hint={t('domains.tileDesc', { count: site.domains.length })}
          value={t('site.value.domains', { count: site.domains.length })}
          onClick={() => go('domains')}
        />
        <ToolCell
          icon={CalendarClock}
          title={t('subscription.title')}
          hint={
            site.renewal === 'expired'
              ? `${t('site.renewal.expired', { count: -site.days_left })} · ${t('subscription.until', { date: formatDate(lang, site.expires_on) })}`
              : t('subscription.until', { date: formatDate(lang, site.expires_on) })
          }
          {...renewalValue(t, site)}
          onClick={() => go('subscription')}
        />
        <ToolCell icon={Mail} title={t('forms.title')} hint={formsHint(t, forms)} {...formsValue(t, forms)} onClick={() => go('forms')} />
        <ToolCell
          icon={FileText}
          title={t('site.holding.title')}
          hint={t('site.holding.tileDesc')}
          {...(site.state === 'active' ? { value: t('site.value.holdingOff') } : { value: t('site.value.holdingOn'), valueKind: 'warn' as const })}
          onClick={() => go('holding')}
        />
      </ToolGrid>

      <ToolGrid title={t('site.group.website')}>
        <ToolCell icon={FolderOpen} title={t('site.files')} hint={t('site.files.desc')} onClick={() => go('files')} />
        <ToolCell icon={FileCode2} title={t('site.editHome')} hint={t('site.editHome.desc')} onClick={() => go('files', { file: '/index.html' })} />
        <ToolCell icon={Upload} title={t('site.replace')} hint={t('site.replace.desc')} onClick={() => go('replace')} />
        <ToolCell icon={GitBranch} title={t('git.title')} hint={t('git.tileDesc')} onClick={() => go('git')} />
        <ToolCell icon={History} title={t('site.releases')} hint={t('site.releases.desc')} onClick={() => go('releases')} />
        <ToolCell icon={Repeat2} title={t('site.redirects')} hint={t('site.redirects.desc')} onClick={() => go('redirects')} />
        <PerformanceSummary siteId={site.id} onOpen={() => go('performance')} />
      </ToolGrid>
    </div>
  )
}

function RenameDialog({ site, open, onOpenChange }: { site: Site; open: boolean; onOpenChange: (o: boolean) => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const refresh = useRefreshSite(site.id)
  const [name, setName] = useState(site.name)
  const [conflict, setConflict] = useState<{ current: Site; changes: string[] } | null>(null)
  const [retrying, setRetrying] = useState(false)
  async function attempt(nextName: string, version: string): Promise<boolean> {
    try {
      await siteApi.update(site.id, { name: nextName, details_version: version })
      await refresh()
      setConflict(null)
      return true
    } catch (e) {
      const cur = conflictCurrent<{ site: Site }>(e)
      if (cur?.site) {
        setConflict({
          current: cur.site,
          changes: objectChanges(t, { name: site.name }, { name: cur.site.name }, { name: t('new.name') }),
        })
        return false
      }
      toast(errorMessage(t, e), 'error')
      return false
    }
  }
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(o) => {
        if (!o) setConflict(null)
        setName(site.name)
        onOpenChange(o)
      }}
      title={t('site.rename')}
      confirmLabel={t('common.save')}
      description={<p>{t('site.renameHint')}</p>}
      errorText={() => ''}
      onConfirm={async () => {
        const ok = await attempt(name, site.details_version ?? '')
        if (!ok) throw new Error('stale')
      }}
    >
      <Field id="site-name" label={t('new.name')} required value={name} onChange={(e) => setName(e.target.value)} />
      {conflict && (
        <ConflictNotice
          changes={conflict.changes}
          busy={retrying}
          onReload={() => {
            putQueryData(qc, keys.site(site.id), conflict.current)
            setName(conflict.current.name)
            setConflict(null)
          }}
          onApplyMine={() => {
            const current = conflict.current
            setRetrying(true)
            void attempt(name, current.details_version ?? '').then((ok) => {
              setRetrying(false)
              if (ok) {
                putQueryData(qc, keys.site(site.id), { ...current, name })
                onOpenChange(false)
              }
            })
          }}
        />
      )}
    </ConfirmDialog>
  )
}
