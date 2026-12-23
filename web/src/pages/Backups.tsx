import { useState } from 'react'
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, DatabaseBackup, History, ListChecks, Plus, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { putQueryData } from '@/api/cache'
import type { BackupOverview, BackupRun, BackupRunsPage, BackupStorage } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { formatBytes, formatDateTime, snapshotTime } from '@/lib/format'
import { usePages } from '@/lib/pages'
import { RestoreSheet } from '@/sheets/RestoreSheet'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { ErrorAlert, Field, Row, SecretField } from '@/ui/form'
import { GuideLink } from '@/ui/guide-link'
import { Pager } from '@/ui/pager'
import { Select } from '@/ui/select'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'
import { StatusText } from '@/ui/status'
import { SavedWithOtherKey } from './KeyBackup'

const key = ['backups'] as const

/** Daily backups: where they go, what happened lately, and bringing sites back. */
export function Backups() {
  const { t } = useI18n()
  const backups = useQuery({
    queryKey: key,
    queryFn: () => api<BackupOverview>('GET', '/api/backups'),
    // Follow a running backup.
    refetchInterval: (q) => (q.state.data?.runs[0]?.state === 'running' ? 2_000 : 30_000),
  })
  if (backups.isPending) {
    return (
      <SettingsCard title={t('backup.title')}>
        <div className="grid gap-3">
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-24 w-full" />
        </div>
      </SettingsCard>
    )
  }
  if (backups.isError) {
    return (
      <div className="grid gap-3">
        <ErrorAlert message={errorMessage(t, backups.error)} />
        <Button variant="outline" size="sm" className="w-fit" onClick={() => void backups.refetch()}>
          {t('common.retry')}
        </Button>
      </div>
    )
  }
  const b = backups.data
  return (
    <>
      {b.configured && <LastRun backups={b} />}
      {b.configured && <RestorePoints backups={b} />}
      <Storage backups={b} />
    </>
  )
}

/** How the last backup went; older ones are in the history sheet. */
function LastRun({ backups: b }: { backups: BackupOverview }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [waiting, setWaiting] = useState(false)
  const [history, setHistory] = useState(false)
  const run = useMutation({
    mutationFn: () => api('POST', '/api/backups/run', {}),
    onSuccess: () => {
      setWaiting(true)
      toast(t('backup.started'))
      // The job starts within a moment; look again soon, then follow it.
      setTimeout(() => {
        void qc.invalidateQueries({ queryKey: key }).finally(() => setWaiting(false))
      }, 1_500)
    },
  })
  const last = b.runs[0]
  const busy = run.isPending || waiting || last?.state === 'running'
  return (
    <SettingsCard
      title={t('backup.title')}
      description={t('backup.hint', { time: b.time, count: b.keep })}
      action={
        <Button disabled={busy} aria-busy={busy || undefined} onClick={() => run.mutate()}>
          {busy ? <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" /> : <DatabaseBackup aria-hidden="true" />}
          {busy ? t('backup.running') : t('backup.now')}
        </Button>
      }
    >
      <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
        {b.storage_error && <ErrorAlert message={t(`errors.${b.storage_error}` as MessageKey)} />}
        {run.isError && <ErrorAlert message={errorMessage(t, run.error)} />}
        {last ? (
          <div className="border p-3">
            <p className="text-muted-foreground mb-1 text-xs">{t('backup.last')}</p>
            <RunDetails run={last} />
          </div>
        ) : (
          <p className="text-muted-foreground text-sm">{t('backup.none')}</p>
        )}
        {last && (
          <Button variant="outline" size="sm" className="pointer-coarse:min-h-11 w-fit" onClick={() => setHistory(true)}>
            <ListChecks aria-hidden="true" />
            {t('backup.history')}
          </Button>
        )}
      </div>
      <StackableSheet open={history} onOpenChange={setHistory} title={t('backup.history')} size="md">
        {history && <RunHistory />}
      </StackableSheet>
    </SettingsCard>
  )
}

const shownErrors = 5

function RunDetails({ run: r }: { run: BackupRun }) {
  const { t, lang } = useI18n()
  return (
      <div className="grid gap-1 text-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span>{formatDateTime(lang, r.started_at)}</span>
          <Status kind={r.state === 'done' ? 'ok' : r.state === 'running' ? 'info' : 'bad'}>{t(`backup.state.${r.state}`)}</Status>
        </div>
        {r.state === 'done' && (
          <span className="text-muted-foreground text-xs">
            {t('backup.summary', {
              count: r.sites,
              sites: r.sites,
              uploaded: r.uploaded,
              size: formatBytes(lang, r.uploaded_bytes),
            })}
          </span>
        )}
        {r.errors.length > 0 && (
          <div className="grid gap-1">
            {r.errors.slice(0, shownErrors).map((e, i) => (
              <div key={`${e.site}-${i}`} className="grid gap-0.5 text-xs">
                <span className="text-destructive break-words">
                  {e.name && <span className="font-medium">{e.name}: </span>}
                  {t(`errors.${e.code}` as MessageKey)}
                </span>
                {e.detail && (
                  <details className="text-muted-foreground">
                    <summary className="hover:underline pointer-coarse:flex pointer-coarse:min-h-11 pointer-coarse:items-center">
                      {t('backup.details')}
                    </summary>
                    <span className="mt-1 block font-mono text-[11px] break-all">{e.detail}</span>
                  </details>
                )}
              </div>
            ))}
            {r.errors.length > shownErrors && <span className="text-muted-foreground text-xs">{t('backup.moreErrors', { count: r.errors.length - shownErrors })}</span>}
          </div>
        )}
      </div>
  )
}

const runStates = ['done', 'failed', 'interrupted', 'running'] as const

/** All backup runs of the last year, one page at a time. */
function RunHistory() {
  const { t } = useI18n()
  const [state, setState] = useState('')
  const runs = useInfiniteQuery({
    queryKey: [...key, 'runs', state],
    queryFn: ({ pageParam }) => api<BackupRunsPage>('GET', `/api/backups/runs?${new URLSearchParams({ limit: '20', state, cursor: pageParam })}`),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    placeholderData: keepPreviousData,
  })
  const pages = usePages(runs, state)
  const shown = pages.page?.runs ?? []
  return (
    <div data-paged="" className="grid gap-4">
      <div className="grid gap-1.5">
        <Label htmlFor="backup-state">{t('audit.result')}</Label>
        <Select
          id="backup-state"
          className="w-full sm:w-fit"
          value={state}
          onChange={setState}
          options={[{ value: '', label: t('audit.resultAll') }, ...runStates.map((s) => ({ value: s, label: t(`backup.state.${s}`) }))]}
        />
      </div>
      <ErrorAlert message={runs.isError ? errorMessage(t, runs.error) : ''} />
      {runs.isPending && <Skeleton className="h-24 w-full" />}
      {runs.isSuccess && shown.length === 0 && <p className="text-muted-foreground text-sm">{t(state ? 'audit.noMatches' : 'backup.none')}</p>}
      {shown.length > 0 && (
        <ul aria-label={t('backup.history')} className="divide-y border-y">
          {shown.map((r) => (
            <li key={r.id} className="py-2.5">
              <RunDetails run={r} />
            </li>
          ))}
        </ul>
      )}
      <Pager pages={pages} />
      <p className="text-muted-foreground text-xs">{t('backup.history.kept')}</p>
    </div>
  )
}

function RestorePoints({ backups: b }: { backups: BackupOverview }) {
  const { t, lang } = useI18n()
  const [open, setOpen] = useState<string | null>(null)
  return (
    <SettingsCard title={t('backup.points')} description={t('backup.points.hint', { count: b.keep })}>
      {b.snapshots.length === 0 && <p className="text-muted-foreground text-sm">{t('backup.points.none')}</p>}
      {b.snapshots.length > 0 && (
        <ul aria-label={t('backup.points')} className="divide-y border">
          {b.snapshots.map((id, i) => (
            <li key={id}>
              <button
                type="button"
                onClick={() => setOpen(id)}
                className="hover:bg-accent/60 focus-visible:bg-accent pointer-coarse:min-h-11 flex w-full items-center gap-3 px-3 py-2.5 text-start text-sm outline-none"
              >
                <History aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
                <span className="min-w-0 flex-1">
                  {formatDateTime(lang, snapshotTime(id))}
                  {i === 0 && <span className="text-muted-foreground ms-2 text-xs">{t('backup.points.newest')}</span>}
                  {b.snapshots_other_key?.includes(id) && (
                    <span className="ms-2">
                      <StatusText kind="warn">{t('backup.points.otherKey')}</StatusText>
                    </span>
                  )}
                </span>
                <span className="text-primary font-medium">{t('restore.open')}</span>
                <ChevronRight aria-hidden="true" className="text-muted-foreground size-4" />
              </button>
            </li>
          ))}
        </ul>
      )}
      <RestoreSheet snapshot={open} onClose={() => setOpen(null)} />
    </SettingsCard>
  )
}

const empty: BackupStorage = { endpoint: '', region: '', bucket: '', prefix: '', access_key: '' }

/** Connection to the S3-compatible storage, e.g. Cloudflare R2. */
function Storage({ backups: b }: { backups: BackupOverview }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const [editing, setEditing] = useState(false)
  const [removing, setRemoving] = useState(false)
  const [conflict, setConflict] = useState<{ current: BackupOverview; changes: string[] } | null>(null)
  const labels = {
    endpoint: t('storage.endpoint'),
    bucket: t('storage.bucket'),
    prefix: t('storage.prefix'),
    region: t('storage.region'),
    access_key: t('storage.accessKey'),
  }
  const changesBetween = (current: BackupOverview) => objectChanges(t, b.storage ?? {}, current.storage ?? {}, labels)
  async function removeStorage(version: string) {
    try {
      await api('DELETE', '/api/backups/storage', { version })
      await qc.invalidateQueries({ queryKey: key })
      setConflict(null)
    } catch (e) {
      const cur = conflictCurrent<BackupOverview>(e)
      if (cur) {
        setConflict({ current: cur, changes: changesBetween(cur) })
        return
      }
      throw e
    }
  }
  return (
    <SettingsCard title={t('storage.title')} description={t('storage.hint')}>
      <div className="mb-3 empty:hidden">
        <SavedWithOtherKey names={['backup.s3.secret']} />
      </div>
      {conflict && (
        <div className="mb-3 min-w-0">
          <ConflictNotice
            changes={conflict.changes}
            onReload={() => {
              putQueryData(qc, key, conflict.current)
              setConflict(null)
            }}
            onApplyMine={() => void removeStorage(conflict.current.storage_version ?? '')}
          />
        </div>
      )}
      {b.storage ? (
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
          <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3 border p-3">
            <Row label={t('storage.endpoint')}>
              <span className="break-all">{b.storage.endpoint}</span>
            </Row>
            <Row label={t('storage.bucket')}>{b.storage.bucket}</Row>
            <Row label={t('storage.prefix')}>{b.storage.prefix}</Row>
          </div>
          {b.source === 'panel' ? (
            <div className="flex min-w-0 flex-wrap gap-2">
              <Button variant="outline" size="sm" onClick={() => setEditing(true)}>
                {t('storage.change')}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                className="text-destructive h-auto max-w-full min-h-8 py-1.5 text-start whitespace-normal"
                onClick={() => setRemoving(true)}
              >
                {t('storage.remove')}
              </Button>
            </div>
          ) : (
            <p className="text-muted-foreground min-w-0 text-xs break-words [overflow-wrap:anywhere]">{t('errors.backup.storage_env')}</p>
          )}
          <p className="text-muted-foreground min-w-0 text-xs break-words [overflow-wrap:anywhere]">{t('storage.recovery')}</p>
        </div>
      ) : (
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
          <p className="text-muted-foreground min-w-0 text-sm break-words">{t('storage.none')}</p>
          <Button className="w-fit" onClick={() => setEditing(true)}>
            <Plus aria-hidden="true" />
            {t('storage.add')}
          </Button>
        </div>
      )}
      <StackableSheet open={editing} onOpenChange={setEditing} title={t(b.storage ? 'storage.change' : 'storage.add')} size="md">
        {editing && <StorageForm storage={b.storage} version={b.storage_version ?? ''} onClose={() => setEditing(false)} />}
      </StackableSheet>
      <ConfirmDialog
        open={removing}
        onOpenChange={setRemoving}
        title={t('storage.remove')}
        confirmLabel={t('storage.remove')}
        destructive
        requireText={b.storage?.bucket}
        description={<p>{t('storage.removeExplain')}</p>}
        onConfirm={async () => {
          await removeStorage(b.storage_version ?? '')
        }}
      />
    </SettingsCard>
  )
}

/** The secret is write-only: it is never sent back to the browser. */
function StorageForm({ storage, version: initialVersion, onClose }: { storage?: BackupStorage; version: string; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [form, setForm] = useState<BackupStorage>(storage ?? empty)
  const [secret, setSecret] = useState('')
  const [version, setVersion] = useState(initialVersion)
  const [conflict, setConflict] = useState<{ current: BackupOverview; changes: string[] } | null>(null)
  const set = (patch: Partial<BackupStorage>) => setForm({ ...form, ...patch })
  const labels = {
    endpoint: t('storage.endpoint'),
    bucket: t('storage.bucket'),
    prefix: t('storage.prefix'),
    region: t('storage.region'),
    access_key: t('storage.accessKey'),
  }
  const save = useMutation({
    mutationFn: (v: string) => api<BackupOverview>('PUT', '/api/backups/storage', { ...form, secret_key: secret, version: v }),
    onSuccess: (data) => {
      putQueryData(qc, key, data)
      setConflict(null)
      toast(t('storage.connected'))
      onClose()
    },
    onError: (e) => {
      const cur = conflictCurrent<BackupOverview>(e)
      if (cur) {
        setConflict({ current: cur, changes: objectChanges(t, storage ?? {}, cur.storage ?? {}, labels) })
      }
    },
  })
  const submit = (v: string) => {
    setConflict(null)
    save.mutate(v)
  }
  return (
    <form
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        submit(version)
      }}
    >
      {conflict ? (
        <ConflictNotice
          changes={conflict.changes}
          busy={save.isPending}
          onReload={() => {
            const cur = conflict.current
            putQueryData(qc, key, cur)
            setForm(cur.storage ?? empty)
            setVersion(cur.storage_version ?? '')
            setSecret('')
            save.reset()
            setConflict(null)
          }}
          onApplyMine={() => submit(conflict.current.storage_version ?? '')}
        />
      ) : (
        <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
      )}
      <p className="bg-muted/50 min-w-0 border p-3 text-sm break-words [overflow-wrap:anywhere]">{t('storage.r2Steps')}</p>
      <div className="-mt-2 flex justify-end">
        <GuideLink guide="r2-backups" />
      </div>
      <Field id="s3-endpoint" type="url" label={t('storage.endpoint')} hint={t('storage.endpointHint')} required disabled={save.isPending} value={form.endpoint} onChange={(e) => set({ endpoint: e.target.value })} autoCapitalize="none" spellCheck={false} />
      <Field id="s3-bucket" label={t('storage.bucket')} hint={t('storage.bucketHint')} disabled={save.isPending} value={form.bucket} onChange={(e) => set({ bucket: e.target.value })} autoCapitalize="none" spellCheck={false} />
      <Field id="s3-access" label={t('storage.accessKey')} required disabled={save.isPending} autoComplete="off" value={form.access_key} onChange={(e) => set({ access_key: e.target.value })} autoCapitalize="none" spellCheck={false} />
      <SecretField
        id="s3-secret"
        label={t('storage.secretKey')}
        hint={t('storage.secretHint')}
        stored={!!storage}
        required={!storage}
        disabled={save.isPending}
        autoComplete="off"
        value={secret}
        onChange={(e) => setSecret(e.target.value)}
      />
      <details className="text-sm">
        <summary className="text-muted-foreground pointer-coarse:flex pointer-coarse:min-h-11 pointer-coarse:items-center">{t('storage.more')}</summary>
        <div className="mt-3 grid gap-4">
          <Field id="s3-prefix" label={t('storage.prefix')} hint={t('storage.prefixHint')} placeholder={'zerostack'} disabled={save.isPending} value={form.prefix} onChange={(e) => set({ prefix: e.target.value })} autoCapitalize="none" spellCheck={false} />
          <Field id="s3-region" label={t('storage.region')} hint={t('storage.regionHint')} placeholder={'auto'} disabled={save.isPending} value={form.region} onChange={(e) => set({ region: e.target.value })} autoCapitalize="none" spellCheck={false} />
        </div>
      </details>
      <div className="flex min-w-0 flex-wrap gap-2">
        <Button type="submit" disabled={save.isPending} aria-busy={save.isPending || undefined}>
          {save.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
          {save.isPending ? t('storage.testing') : t('storage.connect')}
        </Button>
        <Button type="button" variant="ghost" className="h-auto max-w-full min-h-8 py-1.5 whitespace-normal" disabled={save.isPending} onClick={onClose}>
          {t('common.cancel')}
        </Button>
      </div>
    </form>
  )
}
