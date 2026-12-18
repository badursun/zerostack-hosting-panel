import {
  CalendarClock,
  CalendarPlus,
  ChevronRight,
  ExternalLink,
  FileCode2,
  FolderOpen,
  GitBranch,
  Eye,
  Globe,
  History,
  Power,
  Repeat2,
  Trash2,
  Upload,
} from 'lucide-react'
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { siteApi } from '@/api/hooks'
import { errorMessage } from '@/i18n/errors'
import { useToast } from '@/ui/toast'
import type { Site } from '@/api/types'
import { useI18n } from '@/i18n/provider'
import { formatDate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useSheetNav } from '@/ui/nav'
import { DeleteDialog, ExtendDialog, StateDialog } from './ActionSheets'
import { DomainBadge, domainDetail, RenewalBadge, SiteAvatar, StateBadge } from '@/ui/status'

const accent = {
  blue: 'bg-blue-500/10 text-blue-600 dark:text-blue-400',
  violet: 'bg-violet-500/10 text-violet-600 dark:text-violet-400',
  emerald: 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
  amber: 'bg-amber-500/12 text-amber-600 dark:text-amber-400',
  red: 'bg-red-500/10 text-red-600 dark:text-red-400',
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

type Dialog = 'extend' | 'state' | 'delete' | null

export function SiteOverview({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const { open } = useSheetNav()
  const [dialog, setDialog] = useState<Dialog>(null)
  const dialogProps = (name: Exclude<Dialog, null>) => ({ site, open: dialog === name, onOpenChange: (o: boolean) => setDialog(o ? name : null) })
  const primary = site.domains.find((d) => d.primary)
  const go = (panel: string, extra: Record<string, string> = {}) => open({ panel, ...extra })
  const active = site.state === 'active'
  const toast = useToast()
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
    <div className="grid gap-7">
      <ExtendDialog {...dialogProps('extend')} />
      <StateDialog {...dialogProps('state')} />
      <DeleteDialog {...dialogProps('delete')} onNeedSuspend={() => setTimeout(() => setDialog('state'), 0)} />
      {/* Identity and quick actions */}
      <div className="bg-muted/40 grid gap-4 rounded-xl border p-4">
        <div className="flex items-start gap-3">
          <SiteAvatar site={site} size="lg" />
          <div className="grid min-w-0 flex-1 gap-1">
            {primary && (
              <a
                href={`https://${primary.name}/`}
                target="_blank"
                rel="noopener noreferrer"
                className="text-primary inline-flex w-fit items-center gap-1 text-sm font-medium break-all hover:underline"
              >
                {primary.display}
                <ExternalLink aria-hidden="true" className="size-3.5 shrink-0" />
              </a>
            )}
            <div className="flex flex-wrap gap-1.5">
              <StateBadge state={site.state} />
              {primary && <DomainBadge domain={primary} />}
              <RenewalBadge site={site} />
            </div>
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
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
          <Button size="sm" variant="outline" onClick={() => go('files')}>
            <FolderOpen aria-hidden="true" />
            {t('site.files')}
          </Button>
          <Button size="sm" variant="outline" onClick={() => setDialog('state')}>
            <Power aria-hidden="true" />
            {active ? t('site.suspend') : t('site.resume')}
          </Button>
        </div>
      </div>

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
        <Tile icon={Repeat2} color="violet" title={t('site.redirects')} description={t('site.redirects.desc')} onClick={() => go('redirects')} />
        <Tile icon={GitBranch} color="violet" title={t('git.title')} description={t('git.tileDesc')} onClick={() => go('git')} />
        <Tile icon={History} color="blue" title={t('site.releases')} description={t('site.releases.desc')} onClick={() => go('releases')} />
      </Group>

      <Group title={t('site.group.hosting')}>
        <Tile
          icon={Globe}
          color="emerald"
          title={t('site.details')}
          description={t('site.details.desc', { count: site.domains.length })}
          onClick={() => go('details')}
        />
        <Tile
          icon={CalendarPlus}
          color="emerald"
          title={t('site.extend')}
          description={t('site.extend.desc', { date: formatDate(lang, site.expires_on) })}
          onClick={() => setDialog('extend')}
        />
        <Tile
          icon={Power}
          color="amber"
          title={active ? t('site.suspend') : t('site.resume')}
          description={active ? t('site.suspend.desc') : t('site.resume.desc')}
          onClick={() => setDialog('state')}
        />
        <Tile icon={Trash2} color="red" title={t('site.delete')} description={t('site.delete.desc')} onClick={() => setDialog('delete')} />
      </Group>

      <section className="grid gap-2.5">
        <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('site.domains')}</h3>
        <ul className="divide-y rounded-xl border">
          {site.domains.map((d) => (
            <li key={d.name} className="grid gap-1 px-3 py-2.5">
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <Globe aria-hidden="true" className="text-muted-foreground size-4" />
                <span className="font-medium break-all">{d.display}</span>
                <span className="text-muted-foreground text-xs">
                  {d.primary ? t('site.domain.primary') : d.redirect ? t('site.domain.redirects') : ''}
                </span>
                <span className="ms-auto">
                  <DomainBadge domain={d} />
                </span>
              </div>
              {domainDetail(t, d) && <p className="text-muted-foreground ps-6 text-xs break-words">{domainDetail(t, d)}</p>}
            </li>
          ))}
        </ul>
      </section>

      <section className="grid gap-2.5">
        <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('site.dates')}</h3>
        <div className="grid grid-cols-2 gap-2">
          <div className="rounded-xl border p-3">
            <div className="text-muted-foreground flex items-center gap-1.5 text-xs">
              <CalendarClock aria-hidden="true" className="size-3.5" />
              {t('sites.col.opens')}
            </div>
            <div className="mt-1 text-sm font-medium">{formatDate(lang, site.opens_on)}</div>
          </div>
          <div className="rounded-xl border p-3">
            <div className="text-muted-foreground flex items-center gap-1.5 text-xs">
              <CalendarClock aria-hidden="true" className="size-3.5" />
              {t('sites.col.expires')}
            </div>
            <div className="mt-1 text-sm font-medium">{formatDate(lang, site.expires_on)}</div>
          </div>
        </div>
      </section>
    </div>
  )
}
