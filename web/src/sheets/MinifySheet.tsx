import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FileCode2, ShieldCheck } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, performanceApi } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { MinifyPlan, MinifyResult, MinifyStep, Site, SitePerformance } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { Language, MessageKey, Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { formatBytes, formatDateTime } from '@/lib/format'
import { ChoiceList } from '@/ui/choice-list'
import { Console, type ConsoleLine } from '@/ui/console'
import { ConflictNotice } from '@/ui/conflict'
import { ErrorAlert } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { AmountBars, ToolRunning } from '@/ui/tool'
import { useMinifyProgress } from './useMinifyProgress'

/** The newest lines are enough on the screen; the result has the numbers of all. */
const SHOWN = 400

type Paths = ReadonlySet<string>
const none: Paths = new Set()

function reasonText(t: Translate, reason: string | undefined): string {
  const key = `minify.reason.${reason}` as MessageKey
  const text = t(key)
  return text === key ? t('minify.reason.unknown') : text
}

function lineOf(t: Translate, lang: Language, step: MinifyStep, key: string): ConsoleLine {
  const path = step.path ?? ''
  switch (step.kind) {
    case 'scan':
      return { key, tone: 'dim', text: t('minify.line.scan', { count: step.count ?? 0 }) }
    case 'minify':
      return {
        key,
        tone: 'ok',
        text: `✓ ${path}`,
        aside: `${formatBytes(lang, step.before ?? 0)} → ${formatBytes(lang, step.after ?? 0)}`,
      }
    case 'skip':
      return { key, tone: 'dim', text: `· ${path}`, aside: reasonText(t, step.reason) }
    case 'off':
      return { key, tone: 'warn', text: t('minify.line.off') }
    case 'publish':
      return { key, text: t('minify.line.publish') }
    case 'done':
      return { key, tone: 'ok', text: t('minify.line.done') }
    default:
      return {
        key,
        tone: 'bad',
        text: step.reason === 'site.conflict' ? t('minify.line.conflict') : step.reason === 'disk_full' ? t('errors.disk_full') : t('minify.line.error'),
      }
  }
}

/** Minify HTML, CSS and JavaScript: what would change, to choose from → it happens, line by
 * line → what it brought. Nothing starts before the plan was shown. */
export function MinifySheet({ site, data, open, onClose }: { site: Site; data: SitePerformance; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const [keepFiles, setKeepFiles] = useState<Paths>(none)
  const [turningOff, setTurningOff] = useState(false)
  const [conflict, setConflict] = useState<{ current: MinifyPlan; changes: string[]; action: 'on' | 'off' } | null>(null)
  const [turnOffError, setTurnOffError] = useState<unknown>(null)
  const refresh = () => qc.refetchQueries({ queryKey: keys.performance(site.id) })
  const planChanges = (base: MinifyPlan, current: MinifyPlan) =>
    objectChanges(t, { generation: base.generation, enabled: base.enabled }, { generation: current.generation, enabled: current.enabled }, {
      generation: t('conflict.contentVersion'),
      enabled: t('forms.receive.switch'),
    })
  const onConflict = (e: unknown, plan: MinifyPlan, action: 'on' | 'off'): boolean => {
    const cur = conflictCurrent<MinifyPlan>(e)
    if (!cur) return false
    setConflict({ current: cur, action, changes: planChanges(plan, cur) })
    return true
  }
  const startOn = useMutation({
    mutationFn: async (plan: MinifyPlan) => {
      setTurningOff(false)
      await performanceApi.minify(site.id, { generation: plan.generation, version: plan.version, enabled: true, keep_files: [...keepFiles] })
      await refresh()
    },
    onMutate: () => {
      setConflict(null)
      setTurnOffError(null)
    },
    onError: (e, plan) => {
      onConflict(e, plan, 'on')
    },
  })
  const startOff = useMutation({
    mutationFn: async (plan: MinifyPlan) => {
      setTurningOff(true)
      await performanceApi.minify(site.id, { generation: plan.generation, version: plan.version, enabled: false, keep_files: [] })
      await refresh()
    },
    onMutate: () => {
      setConflict(null)
      setTurnOffError(null)
    },
    onError: (e, plan) => {
      onConflict(e, plan, 'off')
    },
  })
  const running = startOn.isPending || startOff.isPending || !!data.pending.minify
  const steps = useMinifyProgress(site.id, open && !!data.pending.minify)
  const lines = useMemo(() => {
    const first = Math.max(0, steps.length - SHOWN)
    return steps.slice(first).map((step, i) => lineOf(t, lang, step, String(first + i)))
  }, [steps, t, lang])
  const last = steps.at(-1)
  const mutError = startOn.error ?? startOff.error
  const broken = !running && (!!mutError || !!data.failed?.minify)
  const done = data.minify && data.minify.result.generation >= site.generation ? data.minify : null
  const step = running ? 2 : done && !broken ? 3 : 1
  const query = useQuery({
    queryKey: ['minify-plan', site.id],
    queryFn: () => performanceApi.minifyPlan(site.id),
    enabled: open && step === 1,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  })
  const plan = step === 1 && !query.isFetching ? query.data : undefined
  const eligible = plan ? plan.files.filter((f) => !f.reason) : []
  const will = eligible.filter((f) => !keepFiles.has(f.path))
  const close = () => {
    setKeepFiles(none)
    setConflict(null)
    setTurnOffError(null)
    onClose()
  }
  const turnOff = () => {
    setConflict(null)
    setTurnOffError(null)
    void performanceApi
      .minifyPlan(site.id)
      .then((loaded) => {
        setTurningOff(true)
        startOff.mutate(loaded)
      })
      .catch((e) => {
        setTurningOff(false)
        const cur = conflictCurrent<MinifyPlan>(e)
        if (cur) {
          setConflict({ current: cur, action: 'off', changes: [] })
          return
        }
        setTurnOffError(e)
      })
  }

  const footer = running ? undefined : step === 3 && done ? (
    done.result.enabled ? (
      <>
        <Button type="button" variant="outline" onClick={() => turnOff()}>
          {t('minify.turnOff')}
        </Button>
        <Button type="button" onClick={close}>
          {t('common.done')}
        </Button>
      </>
    ) : (
      <Button type="button" onClick={close}>
        {t('common.done')}
      </Button>
    )
  ) : plan && plan.enabled ? (
    <>
      <Button type="button" variant="outline" onClick={close}>
        {t('common.done')}
      </Button>
      <Button type="button" variant="outline" onClick={() => turnOff()}>
        {t('minify.turnOff')}
      </Button>
    </>
  ) : (
    <Button type="button" disabled={!plan} onClick={() => plan && startOn.mutate(plan)}>
      {will.length > 0 ? t('minify.start', { count: will.length }) : t('minify.startNone')}
    </Button>
  )

  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => {
        if (o) return
        close()
      }}
      title={t('minify.title')}
      size="lg"
      busy={running}
      footer={footer}
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        <Steps step={step} labels={[t('minify.step.choose'), t('minify.step.run'), t('performance.step.result')]} />
        {turnOffError ? (
          <ErrorAlert message={errorMessage(t, turnOffError)} />
        ) : conflict ? (
          <ConflictNotice
            changes={conflict.changes}
            busy={running}
            onReload={() => {
              putQueryData(qc, ['minify-plan', site.id], conflict.current)
              setKeepFiles(none)
              startOn.reset()
              startOff.reset()
              startOn.reset()
              setConflict(null)
            }}
            onApplyMine={() => {
              if (conflict.action === 'off') startOff.mutate(conflict.current)
              else startOn.mutate(conflict.current)
            }}
          />
        ) : (
          broken && (
            <Notice kind="bad">
              <p role="alert">
                {mutError
                  ? errorMessage(t, mutError)
                  : t(last?.reason === 'site.conflict' ? 'minify.line.conflict' : last?.reason === 'disk_full' ? 'errors.disk_full' : 'minify.line.error')}
              </p>
            </Notice>
          )
        )}
        {step === 1 && query.isFetching && <ToolRunning title={t('minify.planning')} hint={t('minify.planningHint')} />}
        {step === 1 && query.isError && !query.isFetching && (
          <div className="grid gap-3">
            <ErrorAlert message={errorMessage(t, query.error)} />
            <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => void query.refetch()}>
              {t('common.retry')}
            </Button>
          </div>
        )}
        {step === 1 && plan && plan.enabled && (
          <Notice kind="ok">
            <p>{t('minify.onNotice')}</p>
          </Notice>
        )}
        {step === 1 && plan && !plan.enabled && (
          <>
            <div role="status" className="flex items-start gap-3 border p-4">
              <ShieldCheck aria-hidden="true" className="text-muted-foreground mt-0.5 size-5 shrink-0" />
              <div className="grid gap-1">
                <p className="text-sm font-medium">{t('minify.will', { count: will.length, total: eligible.length })}</p>
                <p className="text-muted-foreground text-xs">{t('minify.willHint')}</p>
                {eligible.length > 0 && will.length === eligible.length && (
                  <p className="text-muted-foreground text-xs">
                    {t('minify.planTotals', { before: formatBytes(lang, plan.before), after: formatBytes(lang, plan.after) })}
                  </p>
                )}
              </div>
            </div>
            {plan.files.length > 0 && (
              <ChoiceList
                title={t('minify.planFiles')}
                left={keepFiles}
                onChange={setKeepFiles}
                items={plan.files.map((f) => ({
                  id: f.path,
                  title: f.path,
                  icon: <FileCode2 aria-hidden="true" className="text-muted-foreground size-5 shrink-0" />,
                  aside: `${formatBytes(lang, f.before)} → ${formatBytes(lang, f.after)}`,
                  blocked: f.reason && reasonText(t, f.reason),
                  details: [],
                }))}
              />
            )}
            {eligible.length === 0 && (
              <Notice kind="info">
                <p>{t('minify.nothingPlan')}</p>
              </Notice>
            )}
          </>
        )}
        {step === 2 && (
          <div className="grid gap-3">
            <div className="grid gap-2">
              <p role="status" className="flex items-center justify-between gap-3 text-sm font-medium">
                {t(turningOff ? 'minify.runningOff' : last ? 'minify.running' : 'minify.waiting')}
                <span className="text-muted-foreground text-xs tabular-nums">
                  {last && !turningOff ? t('minify.progress', { done: last.done, total: last.total }) : ''}
                </span>
              </p>
              <progress
                aria-label={t(turningOff ? 'minify.runningOff' : 'minify.running')}
                value={turningOff ? undefined : (last?.done ?? 0)}
                max={Math.max(1, last?.total ?? 1)}
                className="progress h-1.5 w-full"
              />
            </div>
            <Console label={t('minify.log')} lines={lines} />
          </div>
        )}
        {step === 3 && done && <Result result={done.result} finishedAt={done.finished_at} />}
      </div>
    </StackableSheet>
  )
}

function Result({ result, finishedAt }: { result: MinifyResult; finishedAt: number }) {
  const { t, lang } = useI18n()
  const skipped = Object.entries(result.skipped).toSorted((a, b) => b[1] - a[1])
  const heading = 'text-muted-foreground text-xs font-medium tracking-wide uppercase'
  if (!result.enabled) {
    return (
      <div role="status">
        <Notice kind="info">
          <p>{t('minify.offResult')}</p>
        </Notice>
      </div>
    )
  }
  const saved = Math.max(0, result.before_bytes - result.after_bytes)
  return (
    <>
      <div role="status">
        <Notice kind={result.files > 0 ? 'ok' : 'info'}>
          {result.files > 0
            ? t('minify.saved', { count: result.files, savings: formatBytes(lang, saved) })
            : t('minify.nothing')}
        </Notice>
      </div>
      {result.files > 0 && (
        <section aria-label={t('minify.sizes')} className="grid gap-3 border p-4">
          <AmountBars
            before={{ label: t('minify.beforeBrotli'), text: formatBytes(lang, result.before_bytes), value: result.before_bytes }}
            after={{ label: t('minify.afterBrotli'), text: formatBytes(lang, result.after_bytes), value: result.after_bytes }}
          />
          <p className="text-muted-foreground text-xs">
            {t('minify.meta', {
              generation: result.generation,
              files: result.files,
              date: formatDateTime(lang, finishedAt),
            })}
          </p>
        </section>
      )}
      {skipped.length > 0 && (
        <section aria-label={t('minify.skipped')} className="grid gap-2">
          <h3 className={heading}>{t('minify.skipped')}</h3>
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
