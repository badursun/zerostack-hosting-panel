import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, CircleArrowUp, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { keys, updateApi, useUpdateInfo } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'
import { troubleshootingUrl } from '@/lib/guides'
import { changelogFor, changelogSummary, updateCodeText, updateErrorText, updateImageCommand, updateSupportText, updateUnavailableText } from '@/lib/update'
import { ReleaseNotesSheet } from '@/sheets/ReleaseNotesSheet'
import { UpdateSheet } from '@/sheets/UpdateSheet'
import { Copyable } from '@/ui/copyable'
import { ErrorAlert, Row } from '@/ui/form'
import { Markdown } from '@/ui/markdown'
import { Notice } from '@/ui/notice'
import { useToast } from '@/ui/toast'
import { ToolRow } from '@/ui/tool'
import { SettingsCard } from './SettingsCard'

/** Version, last check and a signed new release with its notes; installing opens its own sheet. */
export function UpdatePage() {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const info = useUpdateInfo()
  const [selected, setSelected] = useState<{ from: string; to: string } | null>(null)
  const [notesOpen, setNotesOpen] = useState(false)

  const check = useMutation({
    mutationFn: () => updateApi.check(),
    onSuccess: (fresh) => {
      putQueryData(qc, keys.update, fresh)
      toast(fresh.available ? t('update.toast.found', { version: fresh.release.version }) : t('update.toast.none'))
    },
    onError: (err) => {
      toast(updateErrorText(t, err), 'error')
      void qc.invalidateQueries({ queryKey: keys.update })
    },
  })
  const savePre = useMutation({
    mutationFn: (prereleases: boolean) => updateApi.saveSettings(prereleases),
    onSuccess: (fresh) => {
      putQueryData(qc, keys.update, fresh)
      toast(t('common.saved'))
    },
    onError: (err) => toast(updateErrorText(t, err), 'error'),
  })

  if (info.isPending) {
    return (
      <SettingsCard title={t('settings.nav.update')} description={t('update.hint')}>
        <div className="grid gap-3">
          <Skeleton className="h-5 w-2/3" />
          <Skeleton className="h-5 w-1/2" />
          <Skeleton className="h-9 w-32" />
        </div>
      </SettingsCard>
    )
  }
  if (info.isError) {
    return (
      <SettingsCard title={t('settings.nav.update')} description={t('update.hint')}>
        <div className="grid gap-3">
          <ErrorAlert message={updateErrorText(t, info.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void info.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      </SettingsCard>
    )
  }

  const data = info.data
  const imageVersion = data.image_version ?? ''
  const imageOutdated = imageVersion !== '' && imageVersion !== data.version
  const changelog = changelogFor(data.release.changelog, data.version, data.release.version)
  const summary = changelogSummary(changelog)
  const unavailableKind =
    data.available_reason === 'update.not_newer'
      ? 'ok'
      : data.available_reason === 'update.prerelease'
        ? 'info'
        : 'warn'
  const jobRunning = data.job.state === 'queued' || data.job.state === 'running'
  const checkErrorKind =
    data.check_error === 'update.no_release'
      ? 'info'
      : data.check_error === 'update.channel_updating'
        ? 'warn'
        : 'bad'

  return (
    <>
      <SettingsCard title={t('settings.nav.update')} description={t('update.hint')}>
        <div className="grid gap-5">
          <div className="grid gap-3">
            <Row label={t('update.current')}>
              <span className="font-mono tabular-nums">{data.version}</span>
            </Row>
            {imageOutdated && (
              <Row label={t('update.imageVersion')}>
                <span className="font-mono tabular-nums">{imageVersion}</span>
              </Row>
            )}
            <Row label={t('update.lastCheck')}>
              {data.checked_at > 0 ? formatDateTime(lang, data.checked_at) : t('update.never')}
            </Row>
          </div>

          {imageOutdated && (
            <Notice kind="info">
              <p>{t('update.imageOutdated', { image: imageVersion, version: data.version })}</p>
              <p>{t('update.imageOutdatedFix')}</p>
              <Copyable label={t('update.imageCommand')} value={updateImageCommand(data.version)} block />
              <a
                href={troubleshootingUrl(lang, 'image-still-old')}
                target="_blank"
                rel="noopener noreferrer"
                className="w-fit text-xs underline underline-offset-4 pointer-coarse:min-h-11"
              >
                {t('update.imageOutdatedGuide')}
              </a>
            </Notice>
          )}

          {!data.supported ? (
            <Notice kind="warn">
              <p>{updateSupportText(t, data.reason)}</p>
            </Notice>
          ) : (
            <div className="grid gap-3">
              <div>
                <Button type="button" variant="outline" disabled={check.isPending} onClick={() => check.mutate()}>
                  <RefreshCw
                    aria-hidden="true"
                    className={check.isPending ? 'animate-spin motion-reduce:animate-none' : undefined}
                  />
                  {check.isPending ? t('update.checking') : t('update.check')}
                </Button>
              </div>
              <label className="pointer-coarse:min-h-11 flex items-start gap-3 text-sm">
                <input
                  type="checkbox"
                  className="accent-primary size-5 shrink-0"
                  disabled={savePre.isPending}
                  checked={data.prereleases}
                  onChange={(e) => savePre.mutate(e.target.checked)}
                />
                <span>
                  {t('update.prereleases')}
                  <span className="text-muted-foreground block text-xs">{t('update.prereleasesHint')}</span>
                </span>
              </label>
            </div>
          )}

          {data.supported && data.available && (
            <section className="grid gap-4 border-t pt-5">
              <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
                <h3 className="text-sm font-semibold tracking-tight">
                  {t('update.newVersion', { version: data.release.version })}
                </h3>
                <span className="text-muted-foreground text-xs">
                  {t('update.publishedSize', {
                    date: formatDateTime(lang, data.release.published_at),
                    size: formatBytes(lang, data.release.asset_size),
                  })}
                </span>
              </div>
              {data.mode === 'image' ? (
                <div className="grid gap-2">
                  <p className="text-muted-foreground text-sm">{t('update.imageHint')}</p>
                  <Copyable label={t('update.imageCommand')} value={updateImageCommand(data.release.version)} block />
                </div>
              ) : data.can_apply ? (
                <ToolRow
                  icon={CircleArrowUp}
                  tint="blue"
                  title={t('update.apply.rowTitle', { version: data.release.version })}
                  description={t('update.apply.rowDesc')}
                  onClick={() => setSelected({ from: data.version, to: data.release.version })}
                />
              ) : null}
              {changelog && (
                <div className="grid gap-2">
                  <h4 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('update.changelog')}</h4>
                  {summary.map((s, i) => (
                    <div key={i} className="grid gap-1 text-sm">
                      {summary.length > 1 && s.title && <p className="font-medium">{s.title}</p>}
                      <Markdown source={s.text} className="text-muted-foreground [&>p]:line-clamp-3" />
                    </div>
                  ))}
                  <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => setNotesOpen(true)}>
                    {t('update.notes.open')}
                    <ChevronRight aria-hidden="true" />
                  </Button>
                </div>
              )}
            </section>
          )}

          {data.supported && !data.available && data.check_error && (
            <Notice kind={checkErrorKind}>
              <p>{updateUnavailableText(t, data)}</p>
            </Notice>
          )}
          {data.supported && !data.available && !data.check_error && data.checked_at === 0 && (
            <Notice kind="info">
              <p>{t('update.neverChecked')}</p>
            </Notice>
          )}
          {data.supported && !data.available && !data.check_error && data.checked_at > 0 && data.available_reason && (
            <Notice kind={unavailableKind}>
              <p>{updateUnavailableText(t, data)}</p>
            </Notice>
          )}

          {jobRunning && (
            <Notice kind="info">
              <p>{t('update.inProgress', { version: data.job.version || data.release.version })}</p>
            </Notice>
          )}
          {data.job.state === 'failed' && data.job.error && (
            <Notice kind="bad">
              <p>
                {t('update.lastFailed', {
                  version: data.job.version || data.version,
                  error: updateCodeText(t, data.job.error),
                })}
              </p>
            </Notice>
          )}
        </div>
      </SettingsCard>
      <ReleaseNotesSheet open={notesOpen} onClose={() => setNotesOpen(false)} version={data.release.version} notes={changelog} />
      <UpdateSheet
        open={!!selected}
        onUpdated={() => window.location.reload()}
        onClose={() => setSelected(null)}
        from={selected?.from ?? data.version}
        target={selected?.to ?? data.release.version}
      />
    </>
  )
}
