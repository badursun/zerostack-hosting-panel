import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { ApiError } from '@/api/client'
import { useSites, useSystem, type CreateResult } from '@/api/hooks'
import { newUploadProgressId, uploadForm } from '@/api/upload'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { eachLimited, maxRedirects, planSites, type PlannedSite } from '@/lib/bulk-import'
import { bareDomain } from '@/lib/domain'
import { addYearISO, formatBytes, todayISO } from '@/lib/format'
import { DatePicker } from '@/ui/date-picker'
import { domainProblem } from '@/ui/domain-input'
import { Field } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { cn } from '@/lib/utils'
import { useToast } from '@/ui/toast'
import { invalidateSites } from './common'
import { Progress, uploadProgressView, type SourceKind, type UploadProgressState } from './upload'

/** A row's message: it wraps, unlike the one-word StatusText. A problem is coloured (ADR-0026). */
function Line({ bad, children }: { bad?: boolean; children: React.ReactNode }) {
  return <p className={cn('text-xs [overflow-wrap:anywhere]', bad ? 'font-medium text-[var(--status-bad-fg)]' : 'text-muted-foreground')}>{children}</p>
}

/** Uploads at the same time: enough to keep the server busy while one site is checked and
 * published, few enough to leave bandwidth and memory for the rest of the panel. */
const parallelUploads = 2

type RowState = 'ready' | 'waiting' | 'running' | 'done' | 'failed'
type Row = PlannedSite & { key: string; state: RowState; progress?: UploadProgressState; error?: unknown; siteId?: string }

/** The sheet's close guard: closing while uploads run asks first, then stops them. */
export type BulkGuard = { current: { busy: boolean; kind: SourceKind; abort: () => Promise<{ created: boolean; name: string }> } }

/** Several ZIPs at once: one row per ZIP with name and domain filled in from the export's
 * site.json or the file name, then one button for all. Each site goes through the same
 * create request as a single one, with its redirects. */
export function BulkImport({ files, onClose, guardRef }: { files: File[]; onClose: () => void; guardRef: BulkGuard }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const { open } = useSheetNav()
  const sites = useSites()
  const system = useSystem()
  const maxUpload = system.data?.max_upload ?? 0
  const [rows, setRows] = useState<Row[] | null>(null)
  const [expires, setExpires] = useState(addYearISO(todayISO()))
  const [running, setRunning] = useState(false)
  const controllers = useRef(new Set<AbortController>())
  const stopped = useRef(false)

  useEffect(() => {
    let live = true
    void planSites(files).then((planned) => {
      if (live) setRows(planned.map((p, i) => ({ ...p, key: `${i}:${p.file.name}`, state: 'ready' })))
    })
    return () => {
      live = false
    }
  }, [files])

  const abort = useCallback(async () => {
    stopped.current = true
    for (const c of controllers.current) c.abort()
    await invalidateSites(qc)
    toast(t('bulk.stopped'))
    return { created: false, name: '' }
  }, [qc, t, toast])
  useEffect(() => {
    guardRef.current = { busy: running, kind: 'zip', abort }
  }, [guardRef, running, abort])

  const update = (key: string, change: Partial<Row>) => setRows((rs) => rs?.map((r) => (r.key === key ? { ...r, ...change } : r)) ?? null)

  const pending = (rows ?? []).filter((r) => r.state === 'ready' || r.state === 'failed')
  const problemOf = (r: Row): string => {
    if (r.badManifest) return t('bulk.badManifest', { file: `${r.file.name.slice(0, -4)}.site.json` })
    if (maxUpload > 0 && r.file.size > maxUpload) return errorMessage(t, new ApiError(413, 'upload.too_large', { max: maxUpload, size: r.file.size }))
    if (!r.name.trim()) return t('bulk.noName')
    if (!r.domain.trim()) return t('bulk.noDomain')
    const domain = bareDomain(r.domain)
    const taken = domainProblem(t, domain, sites.data ?? [])
    if (taken) return taken
    if (pending.some((o) => o.key !== r.key && bareDomain(o.domain) === domain)) return t('bulk.duplicate', { domain })
    return ''
  }
  const problems = new Map(pending.map((r) => [r.key, problemOf(r)]))
  const blocked = [...problems.values()].some(Boolean)

  async function importAll() {
    if (!rows || blocked || !pending.length) return
    stopped.current = false
    setRunning(true)
    const todo = pending.map((r) => ({ ...r }))
    for (const r of todo) update(r.key, { state: 'waiting', error: undefined, progress: undefined })
    await eachLimited(todo, parallelUploads, async (r) => {
      if (stopped.current) return
      const controller = new AbortController()
      controllers.current.add(controller)
      update(r.key, { state: 'running', progress: 0 })
      const form = new FormData()
      form.set('name', r.name.trim())
      form.set('domain', bareDomain(r.domain))
      form.set('expires_on', expires)
      if (r.redirects.length) form.set('redirects', JSON.stringify(r.redirects))
      form.set('file', r.file)
      try {
        const res = await uploadForm<CreateResult>('/api/sites', form, (f) => update(r.key, { progress: f < 1 ? f : null }), {
          signal: controller.signal,
          progressId: newUploadProgressId(),
          onServerProgress: (p) => update(r.key, { progress: p.total > 0 ? { done: p.done, total: p.total } : null }),
        })
        update(r.key, { state: 'done', siteId: res.site.id, name: res.site.name, progress: undefined })
      } catch (err) {
        const cancelled = err instanceof ApiError && err.code === 'request.cancelled'
        update(r.key, { state: cancelled ? 'ready' : 'failed', error: cancelled ? undefined : err, progress: undefined })
      } finally {
        controllers.current.delete(controller)
      }
    })
    setRunning(false)
    await invalidateSites(qc)
  }

  if (!rows) return <p className="text-muted-foreground text-sm">{t('bulk.reading')}</p>

  const done = rows.filter((r) => r.state === 'done').length
  const failed = rows.filter((r) => r.state === 'failed').length

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
      <p className="text-muted-foreground text-sm">{t('bulk.intro', { count: rows.length })}</p>
      {!rows.length && <p className="text-sm">{t('bulk.noZips')}</p>}
      <div className="grid gap-1.5">
        <Label htmlFor="bulk-expires">{t('new.expires')}</Label>
        <DatePicker id="bulk-expires" value={expires} onChange={setExpires} required disabled={running || done > 0} />
      </div>
      <ul className="grid gap-3">
        {rows.map((r, i) => {
          const problem = problems.get(r.key) ?? ''
          const locked = running || r.state === 'done'
          const view = uploadProgressView(t, r.progress)
          return (
            <li key={r.key} role="group" aria-label={r.file.name} className="grid min-w-0 gap-3 rounded-lg border p-3">
              <div className="flex min-w-0 items-baseline justify-between gap-3 text-sm">
                <span className="min-w-0 font-medium break-all">{r.file.name}</span>
                <span className="text-muted-foreground shrink-0 text-xs tabular-nums">{formatBytes(lang, r.file.size)}</span>
              </div>
              {r.state === 'done' ? (
                <div className="grid gap-1">
                  <Line>{t('bulk.published', { name: r.name, domain: bareDomain(r.domain) })}</Line>
                  <Button type="button" variant="link" className="h-auto w-fit p-0" onClick={() => open({ new: '', site: r.siteId! }, true)}>
                    {t('new.openSite')}
                  </Button>
                </div>
              ) : (
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field id={`bulk-name-${i}`} label={t('new.name')} required maxLength={200} value={r.name} disabled={locked} onChange={(e) => update(r.key, { name: e.target.value })} />
                  <Field
                    id={`bulk-domain-${i}`}
                    label={t('new.domain')}
                    inputMode="url"
                    autoCapitalize="none"
                    spellCheck={false}
                    value={r.domain}
                    disabled={locked}
                    onChange={(e) => update(r.key, { domain: e.target.value })}
                  />
                </div>
              )}
              {r.state !== 'done' && problem && <Line bad>{problem}</Line>}
              {r.state === 'failed' && !problem && <Line bad>{errorMessage(t, r.error)}</Line>}
              {r.state !== 'done' && r.redirectsInFile > 0 && (
                <Line>
                  {r.redirectsInFile > maxRedirects
                    ? t('bulk.redirectsCut', { count: r.redirectsInFile, max: maxRedirects })
                    : t('bulk.redirects', { count: r.redirectsInFile })}
                </Line>
              )}
              {r.state === 'waiting' && <Line>{t('bulk.waiting')}</Line>}
              {r.state === 'running' && (
                <Progress value={view.value} detail={view.detail} label={typeof r.progress === 'number' ? t('upload.uploading') : t('upload.publishing')} />
              )}
              {r.state === 'ready' && !running && rows.length > 1 && (
                <Button
                  type="button"
                  variant="link"
                  className="text-muted-foreground h-auto w-fit p-0 text-xs"
                  onClick={() => setRows((rs) => rs?.filter((o) => o.key !== r.key) ?? null)}
                >
                  {t('bulk.remove')}
                </Button>
              )}
            </li>
          )
        })}
      </ul>
      {(done > 0 || failed > 0) && !running && <p className="text-sm font-medium">{t('bulk.summary', { done, failed })}</p>}
      {blocked && !running && <p className="text-muted-foreground text-xs">{t('bulk.fixRows')}</p>}
      <div className="flex flex-wrap justify-end gap-2">
        <Button type="button" variant={done > 0 && !running && !pending.length ? 'default' : 'ghost'} onClick={onClose} disabled={running}>
          {done > 0 && !running ? t('common.done') : t('common.cancel')}
        </Button>
        {pending.length > 0 && (
          <Button type="button" onClick={() => void importAll()} disabled={running || blocked}>
            {failed > 0 && failed === pending.length ? t('bulk.retry', { count: pending.length }) : t('bulk.import', { count: pending.length })}
          </Button>
        )}
      </div>
    </div>
  )
}
