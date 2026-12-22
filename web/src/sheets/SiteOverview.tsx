import {
  CalendarClock,
  ChevronRight,
  ExternalLink,
  FileCode2,
  FileText,
  FolderOpen,
  GitBranch,
  Eye,
  Globe,
  History,
  Mail,
  Pencil,
  Repeat2,
  Upload,
} from 'lucide-react'
import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { keys, siteApi, useSiteForms } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import { errorMessage } from '@/i18n/errors'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { useToast } from '@/ui/toast'
import type { Site } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { formatDate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useSheetNav } from '@/ui/nav'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { Field } from '@/ui/form'
import { useRefreshSite } from './common'
import { formsStateText } from './FormsSheet'
import { PerformanceSummary } from './PerformanceSummary'
import { CloudflareShortcuts } from './CloudflareShortcuts'
import { SiteThumbnail } from './SiteThumbnail'
import { DomainBadge, RenewalBadge, StateBadge } from '@/ui/status'

const accent = {
  blue: 'bg-blue-500/10 text-blue-600 dark:text-blue-400',
  violet: 'bg-violet-500/10 text-violet-600 dark:text-violet-400',
  emerald: 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
  amber: 'bg-amber-500/12 text-amber-600 dark:text-amber-400',
} as const

/** A Plesk-style tool tile: tinted icon, title and one line of explanation. */
function Tile({
  icon: Icon,
  title,
  description,
  color,
  onClick,
}: {
  icon: typeof Globe
  title: string
  description: string
  color: keyof typeof accent
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="group bg-card hover:bg-accent/60 focus-visible:ring-ring/50 flex items-center gap-3 rounded-xl border p-3 text-start transition-colors outline-none focus-visible:ring-[3px]"
    >
      <span className={cn('flex size-10 shrink-0 items-center justify-center rounded-lg', accent[color])}>
        <Icon aria-hidden="true" className="size-5" />
      </span>
      <span className="grid min-w-0 flex-1 gap-0.5">
        <span className="text-sm font-medium">{title}</span>
        <span className="text-muted-foreground truncate text-xs">{description}</span>
      </span>
      <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 shrink-0 transition-transform group-hover:translate-x-0.5" />
    </button>
  )
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="grid gap-2.5">
      <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{title}</h3>
      <div className="grid gap-2 sm:grid-cols-2">{children}</div>
    </section>
  )
}

export function SiteOverview({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const { open } = useSheetNav()
  const toast = useToast()
  const [renaming, setRenaming] = useState(false)
  const forms = useSiteForms(site.id).data
  const primary = site.domains.find((d) => d.primary)
  const go = (panel: string, extra: Record<string, string> = {}) => open({ panel, ...extra })
  // Open the tab synchronously (popup blockers), then send it to the signed preview link.
  async function openPreview() {
    const tab = window.open('about:blank', '_blank')
    try {
      const { url } = await siteApi.previewLink(site.id)
      if (tab) {
        tab.opener = null
        tab.location.href = url
      } else window.location.assign(url)
    } catch (e) {
      tab?.close()
      toast(errorMessage(t, e), 'error')
    }
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-7">
      <RenameDialog site={site} open={renaming} onOpenChange={setRenaming} />
      {/* What the site looks like, where it is and how it is doing */}
      <div className="bg-muted/40 grid gap-4 rounded-xl border p-4 sm:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]">
        <SiteThumbnail site={site} onOpen={() => void openPreview()} />
        <div className="grid min-w-0 content-between gap-4">
          <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2">
            <div className="flex min-w-0 items-center gap-1">
              <p className="min-w-0 truncate font-semibold" title={site.name}>
                {site.name}
              </p>
              <Button variant="ghost" size="icon" className="size-7 shrink-0" aria-label={t('site.rename')} onClick={() => setRenaming(true)}>
                <Pencil aria-hidden="true" className="size-3.5" />
              </Button>
            </div>
            {primary && (
              <p className="text-muted-foreground min-w-0 text-sm break-all" title={primary.display}>
                {primary.display}
              </p>
            )}
            <div className="flex min-w-0 flex-wrap gap-1.5">
              <StateBadge state={site.state} />
              {primary && <DomainBadge domain={primary} />}
              {site.renewal !== 'ok' && <RenewalBadge site={site} />}
            </div>
          </div>
          <div className="flex min-w-0 flex-wrap gap-2">
            {primary && (
              <Button asChild size="sm">
                <a href={`https://${primary.name}/`} target="_blank" rel="noopener noreferrer">
                  <ExternalLink aria-hidden="true" />
                  {t('site.visit')}
                </a>
              </Button>
            )}
            <Button size="sm" variant="outline" onClick={() => void openPreview()}>
              <Eye aria-hidden="true" />
              {t('site.preview')}
            </Button>
          </div>
        </div>
      </div>

      <CloudflareShortcuts site={site} />

      <Group title={t('site.group.hosting')}>
        <Tile
          icon={Globe}
          color="emerald"
          title={t('domains.title')}
          description={t('domains.tileDesc', { count: site.domains.length })}
          onClick={() => go('domains')}
        />
        <Tile
          icon={CalendarClock}
          color="amber"
          title={t('subscription.title')}
          description={t('subscription.until', { date: formatDate(lang, site.expires_on) })}
          onClick={() => go('subscription')}
        />
        <Tile
          icon={Mail}
          color="violet"
          title={t('forms.title')}
          description={forms ? formsStateText(t, forms) : t('forms.messages.desc')}
          onClick={() => go('forms')}
        />
        <Tile icon={FileText} color="amber" title={t('site.holding.title')} description={t('site.holding.tileDesc')} onClick={() => go('holding')} />
      </Group>

      <Group title={t('site.group.website')}>
        <Tile icon={FolderOpen} color="blue" title={t('site.files')} description={t('site.files.desc')} onClick={() => go('files')} />
        <Tile
          icon={FileCode2}
          color="blue"
          title={t('site.editHome')}
          description={t('site.editHome.desc')}
          onClick={() => go('files', { file: '/index.html' })}
        />
        <Tile icon={Upload} color="violet" title={t('site.replace')} description={t('site.replace.desc')} onClick={() => go('replace')} />
        <Tile icon={GitBranch} color="violet" title={t('git.title')} description={t('git.tileDesc')} onClick={() => go('git')} />
        <Tile icon={History} color="blue" title={t('site.releases')} description={t('site.releases.desc')} onClick={() => go('releases')} />
        <Tile icon={Repeat2} color="violet" title={t('site.redirects')} description={t('site.redirects.desc')} onClick={() => go('redirects')} />
      </Group>

      <PerformanceSummary siteId={site.id} onOpen={() => go('performance')} />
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
