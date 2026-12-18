import { useMemo, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { FileCode2, FileCheck2, History, Images } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, performanceApi } from '@/api/hooks'
import type { ImageStep, ImagesResult, Site, SitePerformance } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { Language, MessageKey, Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'
import { formatPercent } from '@/lib/performance'
import { Console, type ConsoleLine } from '@/ui/console'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { AmountBars, ToolIntro } from '@/ui/tool'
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
      return { key, tone: 'bad', text: step.reason === 'site.conflict' ? t('images.line.conflict') : t('images.line.error') }
  }
}

/** Images to WebP: what will happen → it happens, line by line → what it brought. */
export function ImagesSheet({ site, data, open, onClose }: { site: Site; data: SitePerformance; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const [again, setAgain] = useState(false)
  const refresh = () => qc.refetchQueries({ queryKey: keys.performance(site.id) })
  const start = useMutation({
    mutationFn: async () => {
      await performanceApi.images(site.id)
      await refresh()
    },
    onSuccess: () => setAgain(false),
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
  const done = data.images
  const step = running ? 2 : done && !again && !broken && !stopped ? 3 : 1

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
          <Button type="button" onClick={() => start.mutate()}>
            {t('images.start')}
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
        <Steps step={step} labels={[t('performance.step.what'), t('images.step.run'), t('performance.step.result')]} />
        {broken && (
          <Notice kind="bad">
            <p role="alert">{start.isError ? errorMessage(t, start.error) : t(last?.reason === 'site.conflict' ? 'images.line.conflict' : 'images.line.error')}</p>
          </Notice>
        )}
        {stopped && <Notice kind="warn">{t('images.line.stopped')}</Notice>}
        {step === 1 && (
          <ToolIntro
            icon={Images}
            tint="amber"
            title={t('images.intro')}
            facts={[
              { icon: FileCode2, text: t('images.fact.names') },
              { icon: FileCheck2, text: t('images.fact.originals') },
              { icon: History, text: t('images.fact.release') },
            ]}
          />
        )}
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
