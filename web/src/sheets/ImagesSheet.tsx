import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FileCode2, ShieldCheck } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, performanceApi, siteApi } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { ImagesPlan, ImageStep, ImagesResult, Site, SitePerformance } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { Language, MessageKey, Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { formatBytes, formatDateTime } from '@/lib/format'
import { formatPercent } from '@/lib/performance'
import { ChoiceList } from '@/ui/choice-list'
import { Console, type ConsoleLine } from '@/ui/console'
import { ConflictNotice } from '@/ui/conflict'
import { ErrorAlert } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { AmountBars, ToolRunning } from '@/ui/tool'
import { useImageProgress } from './useImageProgress'

/** The newest lines are enough on the screen; the result has the numbers of all. */
const SHOWN = 400

function reasonText(t: Translate, reason: string | undefined): string {
  const key = `images.reason.${reason}` as MessageKey
  const text = t(key)
  return text === key ? t('images.reason.unreadable') : text
}

function less(lang: Language, before: number, after: number): string {
  return before > 0 ? `−${formatPercent(lang, Math.max(0, 1 - after / before))}` : ''
}

function lineOf(t: Translate, lang: Language, step: ImageStep, key: string): ConsoleLine {
  const path = step.path ?? ''
  switch (step.kind) {
    case 'scan':
      return { key, tone: 'dim', text: t('images.line.scan', { files: step.count ?? 0, images: step.total }) }
    case 'convert':
      return {
        key,
        tone: 'ok',
        text: `✓ ${path} → ${(step.to ?? '').split('/').pop()}`,
        aside: `${formatBytes(lang, step.before ?? 0)} → ${formatBytes(lang, step.after ?? 0)}  ${less(lang, step.before ?? 0, step.after ?? 0)}`,
      }
    case 'skip':
      return { key, tone: 'dim', text: `· ${path}`, aside: reasonText(t, step.reason) }
    case 'rewrite':
      return { key, text: `✎ ${path}`, aside: t('images.line.names', { count: step.count ?? 0 }) }
    case 'keep':
      return { key, tone: 'warn', text: `! ${path}`, aside: reasonText(t, step.reason) }
    case 'publish':
      return { key, text: t('images.line.publish') }
    case 'done':
      return { key, tone: 'ok', text: t('images.line.done') }
    case 'stopped':
      return { key, tone: 'warn', text: t('images.line.stopped') }
    default:
      return {
        key,
        tone: 'bad',
        text: step.reason === 'site.conflict' ? t('images.line.conflict') : step.reason === 'disk_full' ? t('errors.disk_full') : t('images.line.error'),
      }
  }
}

type Paths = ReadonlySet<string>
const none: Paths = new Set()

/** The images that get a copy: those not left out that at least one file to be rewritten names. */
function converted(plan: ImagesPlan, keepImages: Paths, keepFiles: Paths) {
  const rewritten = new Set(plan.files.filter((f) => !f.reason && !keepFiles.has(f.path)).map((f) => f.path))
  const images = plan.images.filter((i) => !i.reason && !keepImages.has(i.path) && i.files.some((f) => rewritten.has(f)))
  const paths = new Set(images.map((i) => i.path))
  return { images, files: plan.files.filter((f) => rewritten.has(f.path) && f.images.some((i) => paths.has(i))) }
}

/** Images to WebP: what would change, to choose from → it happens, line by line → what it brought.
 * Nothing starts before the plan was shown. */
export function ImagesSheet({ site, data, open, onClose }: { site: Site; data: SitePerformance; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const [again, setAgain] = useState(false)
  const [keepImages, setKeepImages] = useState<Paths>(none)
  const [keepFiles, setKeepFiles] = useState<Paths>(none)
  const [conflict, setConflict] = useState<{ current: ImagesPlan; changes: string[] } | null>(null)
  const refresh = () => qc.refetchQueries({ queryKey: keys.performance(site.id) })
  const start = useMutation({
    mutationFn: async (plan: ImagesPlan) => {
      await performanceApi.images(site.id, {
        generation: plan.generation,
        version: plan.version,
        keep_images: [...keepImages],
        keep_files: [...keepFiles],
      })
      await refresh()
    },
    onMutate: () => setConflict(null),
    onSuccess: () => setAgain(false),
    onError: (e, plan) => {
      const cur = conflictCurrent<ImagesPlan>(e)
      if (cur) {
        setConflict({
          current: cur,
          changes: objectChanges(
            t,
            { generation: plan.generation },
            { generation: cur.generation },
            { generation: t('conflict.contentVersion') },
          ),
        })
      }
    },
  })
  const stop = useMutation({ mutationFn: () => performanceApi.imagesStop(site.id), onSettled: refresh })
  const running = start.isPending || !!data.pending.images
  const steps = useImageProgress(site.id, open && !!data.pending.images)
  const lines = useMemo(() => {
    const first = Math.max(0, steps.length - SHOWN)
    return steps.slice(first).map((step, i) => lineOf(t, lang, step, String(first + i)))
  }, [steps, t, lang])
  const last = steps.at(-1)
  const broken = !running && (start.isError || !!data.failed?.images)
  const stopped = !running && last?.kind === 'stopped'
  // A result from before the site changed says nothing about the site as it is now.
  const done = data.images && data.images.result.generation >= site.generation ? data.images : null
  const step = running ? 2 : done && !again && !broken && !stopped ? 3 : 1
  const query = useQuery({ queryKey: ['images-plan', site.id], queryFn: () => performanceApi.imagesPlan(site.id), enabled: open && step === 1, staleTime: 0, gcTime: 0, refetchOnWindowFocus: false })
  const plan = step === 1 && !query.isFetching ? query.data : undefined
  const will = plan && converted(plan, keepImages, keepFiles)

  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => {
        if (o) return
        setAgain(false)
        onClose()
      }}
      title={t('images.title')}
      size="lg"
      busy={running}
      footer={
        step === 1 ? (
          <Button type="button" disabled={!plan || !will || will.images.length === 0} onClick={() => plan && start.mutate(plan)}>
            {will && will.images.length > 0 ? t('images.start', { count: will.images.length }) : t('images.startNone')}
          </Button>
        ) : step === 2 ? (
          <Button type="button" variant="outline" disabled={stop.isPending || last?.kind === 'publish'} onClick={() => stop.mutate()}>
            {t('images.stop')}
          </Button>
        ) : (
          <>
            <Button type="button" variant="outline" onClick={() => setAgain(true)}>
              {t('images.again')}
            </Button>
            <Button type="button" onClick={onClose}>
              {t('common.done')}
            </Button>
          </>
        )
      }
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        <Steps step={step} labels={[t('images.step.choose'), t('images.step.run'), t('performance.step.result')]} />
        {conflict ? (
          <ConflictNotice
            changes={conflict.changes}
            busy={running}
            onReload={() => {
              putQueryData(qc, ['images-plan', site.id], conflict.current)
              setKeepImages(none)
              setKeepFiles(none)
              start.reset()
              setConflict(null)
            }}
            onApplyMine={() => start.mutate(conflict.current)}
          />
        ) : (
          broken && (
            <Notice kind="bad">
              <p role="alert">{start.isError ? errorMessage(t, start.error) : t(last?.reason === 'site.conflict' ? 'images.line.conflict' : last?.reason === 'disk_full' ? 'errors.disk_full' : 'images.line.error')}</p>
            </Notice>
          )
        )}
        {stopped && <Notice kind="warn">{t('images.line.stopped')}</Notice>}
        {step === 1 && query.isFetching && <ToolRunning title={t('images.planning')} hint={t('images.planningHint')} />}
        {step === 1 && query.isError && !query.isFetching && (
          <div className="grid gap-3">
            <ErrorAlert message={errorMessage(t, query.error)} />
            <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => void query.refetch()}>
              {t('common.retry')}
            </Button>
          </div>
        )}
        {plan && will && (plan.images.length === 0 ? <Notice>{t('images.noneLeft')}</Notice> : (
          <>
            <div role="status" className="flex items-start gap-3 border p-4">
              <ShieldCheck aria-hidden="true" className="text-primary mt-0.5 size-5 shrink-0" />
              <div className="grid gap-1">
                <p className="text-sm font-medium">{`${t('images.willImages', { count: will.images.length })} · ${t('images.willFiles', { count: will.files.length })}`}</p>
                <p className="text-muted-foreground text-xs">{t('images.willHint')}</p>
              </div>
            </div>
            <ChoiceList
              title={t('images.planImages')}
              left={keepImages}
              onChange={setKeepImages}
              items={plan.images.map((i) => ({
                id: i.path,
                title: i.path,
                picture: siteApi.rawURL(site.id, i.path),
                aside: `${formatBytes(lang, i.size)} · ${t('images.usedIn', { count: i.files.length })}`,
                blocked: i.reason && reasonText(t, i.reason),
                details: i.files,
              }))}
            />
            <ChoiceList
              title={t('images.planFiles')}
              left={keepFiles}
              onChange={setKeepFiles}
              items={plan.files.map((f) => ({
                id: f.path,
                title: f.path,
                icon: <FileCode2 aria-hidden="true" className="text-muted-foreground size-5 shrink-0" />,
                aside: t('images.names', { count: f.images.filter((i) => will.images.some((w) => w.path === i)).length }),
                blocked: f.reason && reasonText(t, f.reason),
                details: f.images,
              }))}
            />
          </>
        ))}
        {plan && plan.unused_total > 0 && <Unused site={site} plan={plan} />}
        {step === 2 && (
          <div className="grid gap-3">
            <div className="grid gap-2">
              <p role="status" className="flex items-center justify-between gap-3 text-sm font-medium">
                {last ? t('images.running') : t('images.waiting')}
                <span className="text-muted-foreground text-xs tabular-nums">{last ? t('images.progress', { done: last.done, total: last.total }) : ''}</span>
              </p>
              <progress aria-label={t('images.running')} value={last?.done ?? 0} max={Math.max(1, last?.total ?? 1)} className="progress h-1.5 w-full" />
            </div>
            <Console label={t('images.log')} lines={lines} />
          </div>
        )}
        {step === 3 && done && <Result result={done.result} finishedAt={done.finished_at} />}
      </div>
    </StackableSheet>
  )
}

/** Pictures that are there but not converted, and why: otherwise a fresh upload seems overlooked. */
function Unused({ site, plan }: { site: Site; plan: ImagesPlan }) {
  const { t, lang } = useI18n()
  const more = plan.unused_total - plan.unused.length
  return (
    <section aria-label={t('images.unused')} className="grid gap-2">
      <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{`${t('images.unused')} · ${plan.unused_total}`}</h3>
      <p className="text-muted-foreground text-xs">{t('images.unusedHint')}</p>
      <ul className="max-h-72 divide-y overflow-y-auto overscroll-contain border text-sm">
        {plan.unused.map((image) => (
          <li key={image.path} className="flex items-center gap-3 px-3 py-2">
            <img src={siteApi.rawURL(site.id, image.path)} alt="" loading="lazy" decoding="async" className="bg-muted size-10 shrink-0 object-cover" />
            <span className="grid min-w-0 flex-1 gap-0.5">
              <span className="font-medium break-all">{image.path}</span>
              <span className="text-muted-foreground text-xs">{`${formatBytes(lang, image.size)} · ${t(`images.unused.${image.reason}`)}`}</span>
            </span>
          </li>
        ))}
        {more > 0 && <li className="text-muted-foreground px-3 py-2 text-xs tabular-nums">{`+${more}`}</li>}
      </ul>
    </section>
  )
}

function Result({ result, finishedAt }: { result: ImagesResult; finishedAt: number }) {
  const { t, lang } = useI18n()
  const skipped = Object.entries(result.skipped).toSorted((a, b) => b[1] - a[1])
  const heading = 'text-muted-foreground text-xs font-medium tracking-wide uppercase'
  return (
    <>
      <div role="status">
        <Notice kind={result.converted > 0 ? 'ok' : 'info'}>
          {result.converted > 0
            ? t('images.saved', { count: result.converted, savings: formatBytes(lang, result.before_bytes - result.after_bytes) })
            : t(result.used > 0 ? 'images.nothing' : 'images.noImages')}
        </Notice>
      </div>
      {result.converted > 0 && (result.lossy ?? 0) > 0 && (
        <Notice kind="warn">
          <p>{t('images.lossy', { count: result.lossy ?? 0 })}</p>
        </Notice>
      )}
      {result.converted > 0 && (
        <section aria-label={t('images.sizes')} className="grid gap-3 border p-4">
          <AmountBars
            before={{ label: t('change.now.before'), text: formatBytes(lang, result.before_bytes), value: result.before_bytes }}
            after={{ label: t('change.after'), text: formatBytes(lang, result.after_bytes), value: result.after_bytes }}
          />
          <p className="text-muted-foreground text-xs">
            {t('images.meta', { generation: result.generation, names: result.references, files: result.files, date: formatDateTime(lang, finishedAt) })}
          </p>
        </section>
      )}
      {result.converted > 0 && result.pages.length > 0 && (
        <section aria-label={t('images.pages')} className="grid gap-2">
          <h3 className={heading}>{t('images.pages')}</h3>
          <ul className="max-h-72 divide-y overflow-y-auto overscroll-contain border text-sm">
            {result.pages.map((page) => (
              <li key={page.path} className="flex flex-wrap items-center gap-x-4 gap-y-0.5 px-3 py-2">
                <span className="min-w-0 flex-1 basis-40 font-medium break-all">{page.path}</span>
                <span className="text-muted-foreground text-xs tabular-nums">
                  {formatBytes(lang, page.before)} → <span className="text-foreground font-medium">{formatBytes(lang, page.after)}</span>
                </span>
                <span className="w-12 text-end text-xs font-medium text-[var(--status-ok-fg)] tabular-nums">{page.after < page.before ? less(lang, page.before, page.after) : ''}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
      {skipped.length > 0 && (
        <section aria-label={t('images.skipped')} className="grid gap-2">
          <h3 className={heading}>{t('images.skipped')}</h3>
          <ul className="divide-y border text-sm">
            {skipped.map(([reason, count]) => (
              <li key={reason} className="flex items-center justify-between gap-3 px-3 py-2">
                {reasonText(t, reason)}
                <span className="text-muted-foreground text-xs tabular-nums">{count}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </>
  )
}
