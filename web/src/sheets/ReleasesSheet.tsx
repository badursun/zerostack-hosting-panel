import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { History, RotateCcw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, siteApi, useReleases } from '@/api/hooks'
import type { Release, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { formatBytes, formatDateTime } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert } from '@/ui/form'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { useRefreshSite } from './common'

const reasons: Record<string, MessageKey> = {
  create: 'release.reason.create',
  replace: 'release.reason.replace',
  edit: 'release.reason.edit',
  upload: 'release.reason.upload',
  mkdir: 'release.reason.mkdir',
  rename: 'release.reason.rename',
  delete: 'release.reason.delete',
  redirects: 'release.reason.redirects',
  rollback: 'release.reason.rollback',
  git: 'release.reason.git',
  url: 'release.reason.url',
  restore: 'release.reason.restore',
  optimize: 'release.reason.optimize',
  images: 'release.reason.images',
  minify: 'release.reason.minify',
  minify_off: 'release.reason.minify_off',
  forms: 'release.reason.forms',
}

/** The release catalog: the newest releases of the site, each one click from being live again. */
export function ReleasesSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const refresh = useRefreshSite(site.id)
  const releases = useReleases(open ? site.id : null)
  const [target, setTarget] = useState<Release | null>(null)
  const domain = site.domains.find((d) => d.primary)?.display ?? site.name

  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && onClose()}
      title={t('site.releases')}
      subtitle={releases.data ? t('releases.retained', { count: releases.data.retain }) : undefined}
      size="lg"
      loading={open && releases.isPending}
    >
      {releases.isError && <ErrorAlert message={errorMessage(t, releases.error)} />}
      <ConfirmDialog
        open={target !== null}
        onOpenChange={(o) => !o && setTarget(null)}
        title={t('releases.rollbackTitle', { n: target?.generation ?? 0 })}
        confirmLabel={t('releases.rollback')}
        destructive
        requireText={domain}
        description={
          <p>
            {t('releases.rollbackExplain', {
              n: target?.generation ?? 0,
              date: target ? formatDateTime(lang, target.created_at) : '',
            })}
          </p>
        }
        onConfirm={async () => {
          if (!target) return
          await siteApi.rollback(site.id, target.generation)
          await Promise.all([refresh(), qc.invalidateQueries({ queryKey: keys.releases(site.id) }), qc.invalidateQueries({ queryKey: keys.files(site.id) })])
          toast(t('releases.rolledBack', { n: target.generation }))
        }}
      />
      <ol className="grid gap-2">
        {(releases.data?.releases ?? []).map((r) => (
          <li key={r.generation} className="bg-card flex flex-wrap items-center gap-3 rounded-xl border p-3">
            <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg text-xs font-semibold">
              #{r.generation}
            </span>
            <span className="grid min-w-0 flex-1 gap-0.5">
              <span className="flex flex-wrap items-center gap-2 text-sm font-medium">
                {reasons[r.reason] ? t(reasons[r.reason]!) : r.reason}
                {r.current && <Status kind="ok">{t('releases.current')}</Status>}
              </span>
              <span className="text-muted-foreground truncate text-xs">
                {formatDateTime(lang, r.created_at)} · {t('releases.files', { count: r.files })} · {formatBytes(lang, r.bytes)}
                {r.source && ` · ${r.source}`}
              </span>
            </span>
            {!r.current && (
              <Button variant="outline" size="sm" className="max-sm:w-full" disabled={!r.available} onClick={() => setTarget(r)}>
                <RotateCcw aria-hidden="true" />
                {t('releases.rollback')}
              </Button>
            )}
          </li>
        ))}
      </ol>
      {releases.isSuccess && releases.data.releases.length === 0 && (
        <p className="text-muted-foreground flex items-center gap-2 text-sm">
          <History aria-hidden="true" className="size-4" />
          {t('releases.empty')}
        </p>
      )}
    </StackableSheet>
  )
}
