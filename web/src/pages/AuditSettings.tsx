import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Download } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { auditApi, useAuditArchives, useAuditSettings } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { AuditSettings as AuditSettingsData } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert } from '@/ui/form'
import { Select } from '@/ui/select'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'

type PendingShorten = { days: number; without_storage: AuditSettingsData['without_storage']; affected: number; willDelete: boolean }

function AuditRetentionSection({ settings }: { settings: AuditSettingsData }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [days, setDays] = useState<number | null>(null)
  const [withoutStorage, setWithoutStorage] = useState<AuditSettingsData['without_storage'] | null>(null)
  const [checking, setChecking] = useState(false)
  const [error, setError] = useState('')
  const [pending, setPending] = useState<PendingShorten | null>(null)
  const selectedDays = days ?? settings.retention_days
  const selectedStorage = withoutStorage ?? settings.without_storage
  const changed = selectedDays !== settings.retention_days || selectedStorage !== settings.without_storage
  const env = settings.source === 'env'
  const save = useMutation({
    mutationFn: auditApi.saveSettings,
    onSuccess: (data) => {
      putQueryData(qc, ['audit', 'settings'], data)
      setDays(null)
      setWithoutStorage(null)
      setError('')
      toast(t('audit.retention.saved'))
      void qc.invalidateQueries({ queryKey: ['audit'], predicate: (q) => q.queryKey[1] !== 'settings' })
    },
  })

  /** Days set by the environment cannot be sent; the storage choice still can. */
  const changes = (retention_days: number, without_storage: AuditSettingsData['without_storage']) =>
    env ? { without_storage } : { retention_days, without_storage }

  async function requestSave() {
    if (!changed || save.isPending || checking) return
    setError('')
    // Without storage, switching to "delete" removes the entries that were kept until now.
    const dropsWaiting = !settings.archive.configured && selectedStorage === 'delete' && (settings.waiting ?? 0) > 0
    if (dropsWaiting && selectedDays === settings.retention_days) {
      setPending({ days: selectedDays, without_storage: selectedStorage, affected: settings.waiting ?? 0, willDelete: true })
      return
    }
    if (selectedDays < settings.retention_days || dropsWaiting) {
      setChecking(true)
      try {
        const { affected } = await auditApi.impact(selectedDays)
        const willDelete = settings.archive.configured || selectedStorage === 'delete'
        setPending({ days: selectedDays, without_storage: selectedStorage, affected, willDelete })
      } catch (e) {
        setError(errorMessage(t, e))
      } finally {
        setChecking(false)
      }
      return
    }
    try {
      await save.mutateAsync(changes(selectedDays, selectedStorage))
    } catch (e) {
      setError(errorMessage(t, e))
    }
  }

  return (
    <SettingsCard title={t('audit.retention.title')} description={t('audit.retention.hint')}>
      <div className="grid max-w-xl gap-4">
        <ErrorAlert message={error} />
        <div className="grid gap-1.5">
          <Label htmlFor="audit-retention-days">{t('audit.retention.days')}</Label>
          <Select
            id="audit-retention-days"
            className="w-full sm:w-fit"
            disabled={env || save.isPending || checking}
            value={String(selectedDays)}
            onChange={(value) => setDays(Number(value))}
            /* The environment may ask for a number of days that is not in the list. */
            options={(env ? [settings.retention_days] : settings.allowed_days).map((d) => ({
              value: String(d),
              label: t('audit.retention.daysOption', { count: d }),
            }))}
          />
        </div>
        <div className="grid gap-1.5">
          <Label htmlFor="audit-without-storage">{t('audit.retention.withoutStorage')}</Label>
          <Select
            id="audit-without-storage"
            className="w-full sm:w-fit"
            disabled={save.isPending || checking}
            value={selectedStorage}
            onChange={(value) => setWithoutStorage(value as AuditSettingsData['without_storage'])}
            options={[
              { value: 'keep', label: t('audit.withoutStorage.keep') },
              { value: 'delete', label: t('audit.withoutStorage.delete') },
            ]}
          />
          <p className="text-muted-foreground text-xs">{t('audit.retention.withoutStorageHint')}</p>
        </div>
        <p className="text-muted-foreground text-xs">
          {settings.archive.configured ? t('audit.retention.archiveOn') : t('audit.retention.archiveOff')}
        </p>
        {typeof settings.waiting === 'number' && settings.waiting > 0 && (
          <p role="status" className="text-xs font-medium text-[var(--status-warn-fg)]">
            {t('audit.retention.waiting', { count: settings.waiting })}
          </p>
        )}
        {env && <p className="text-muted-foreground text-xs">{t('audit.retention.env')}</p>}
          <Button
            type="button"
            variant="outline"
            className="w-fit max-sm:w-full"
            disabled={!changed || save.isPending || checking}
            onClick={() => void requestSave()}
          >
            {checking ? t('audit.retention.checking') : save.isPending ? t('audit.retention.saving') : t('common.save')}
          </Button>
      </div>
      {pending && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && setPending(null)}
          title={t(pending.days < settings.retention_days ? 'audit.retention.confirmTitle' : 'audit.retention.policyTitle')}
          confirmLabel={pending.willDelete ? t(pending.days < settings.retention_days ? 'audit.retention.confirmDelete' : 'audit.retention.policyConfirm') : t('audit.retention.confirmKeep')}
          destructive={pending.willDelete}
          requireText={pending.willDelete ? String(pending.days) : undefined}
          description={
            <div className="grid gap-2">
              <p>
                {pending.willDelete
                  ? t('audit.retention.willDelete', { count: pending.affected, days: pending.days })
                  : t('audit.retention.willKeep', { count: pending.affected, days: pending.days })}
              </p>
              <p>
                {pending.willDelete
                  ? settings.archive.configured
                    ? t('audit.retention.archiveNote')
                    : t('audit.retention.deleteNote')
                  : t('audit.retention.keepNote')}
              </p>
            </div>
          }
          onConfirm={() => save.mutateAsync(changes(pending.days, pending.without_storage))}
        />
      )}
    </SettingsCard>
  )
}

function AuditArchivesSection({ configured }: { configured: boolean }) {
  const { t, lang } = useI18n()
  const archives = useAuditArchives(configured)
  return (
    <SettingsCard title={t('audit.archive.title')} description={t('audit.archive.hint')}>
      {!configured ? (
        <p className="text-muted-foreground text-sm">{t('audit.archive.unconfigured')}</p>
      ) : archives.isPending ? (
        <div className="grid gap-3">
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-8 w-full" />
        </div>
      ) : archives.isError ? (
        <div className="grid gap-3">
          <ErrorAlert message={errorMessage(t, archives.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void archives.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      ) : archives.data.length === 0 ? (
        <p className="text-muted-foreground text-sm">{t('audit.archive.none')}</p>
      ) : (
        <ul className="divide-y border-y">
          {archives.data.map((a) => (
            <li key={a.name} className="flex flex-wrap items-center gap-2 py-2.5 text-sm">
              <span className="grid min-w-0 flex-1 gap-0.5">
                <span className="font-mono text-xs break-all">{a.name}</span>
                <span className="text-muted-foreground text-xs">
                  {formatDateTime(lang, a.modified)} · {formatBytes(lang, a.size)}
                </span>
              </span>
              <Button asChild variant="outline" size="sm" className="max-sm:w-full">
                <a href={auditApi.archiveURL(a.name)} download>
                  <Download aria-hidden="true" />
                  {t('audit.archive.download')}
                </a>
              </Button>
            </li>
          ))}
        </ul>
      )}
    </SettingsCard>
  )
}

/** Audit log retention and archive list, shown under Settings → Security. */
export function AuditSettingsSection() {
  const { t } = useI18n()
  const settings = useAuditSettings()
  if (settings.isPending) {
    return (
      <SettingsCard title={t('audit.retention.title')}>
        <div className="grid gap-3">
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-9 w-full" />
        </div>
      </SettingsCard>
    )
  }
  if (settings.isError) {
    return (
      <SettingsCard title={t('audit.retention.title')}>
        <div className="grid gap-3">
          <ErrorAlert message={errorMessage(t, settings.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void settings.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      </SettingsCard>
    )
  }
  return (
    <>
      <AuditRetentionSection settings={settings.data} />
      <AuditArchivesSection configured={settings.data.archive.configured} />
    </>
  )
}
