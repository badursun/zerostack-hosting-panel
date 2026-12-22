import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ChevronRight, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, performanceApi, usePerformance } from '@/api/hooks'
import type { PerformanceLoadtest, PerformanceStats } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'
import { formatMs, formatPercent, formatRps, formatSignedBytes, loadtestErrorText } from '@/lib/performance'
import { ErrorAlert, Field } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { ToolRunning } from '@/ui/tool'

type PresetName = 'light' | 'standard' | 'heavy'
const presets: { name: PresetName; label: MessageKey; description: MessageKey }[] = [
  { name: 'light', label: 'performance.loadtest.preset.light', description: 'performance.loadtest.preset.lightDesc' },
  { name: 'standard', label: 'performance.loadtest.preset.standard', description: 'performance.loadtest.preset.standardDesc' },
  { name: 'heavy', label: 'performance.loadtest.preset.heavy', description: 'performance.loadtest.preset.heavyDesc' },
]

function numberProblem(t: ReturnType<typeof useI18n>['t'], value: string, min: number, max: number): string {
  const trimmed = value.trim()
  if (!trimmed) return ''
  if (!/^\d+$/.test(trimmed)) return t('performance.loadtest.number', { min, max })
  const n = Number(trimmed)
  return n < min || n > max ? t('performance.loadtest.number', { min, max }) : ''
}

function formatSeconds(lang: 'en' | 'tr', value: number): string {
  return new Intl.NumberFormat(lang, { style: 'unit', unit: 'second', unitDisplay: 'short', maximumFractionDigits: 2 }).format(value)
}

function StatsRow({ label, stats, lang }: { label: string; stats: PerformanceStats; lang: 'en' | 'tr' }) {
  const enc = stats.encodings ?? {}
  return (
    <tr>
      <th scope="row" className="px-2 py-1.5 text-start font-medium whitespace-nowrap">
        {label}
      </th>
      <td className="px-2 py-1.5 text-end">{stats.count}</td>
      <td className="px-2 py-1.5 text-end">{formatRps(lang, stats.throughput_rps)}</td>
      <td className="px-2 py-1.5 text-end">{formatMs(lang, stats.avg_ms)}</td>
      <td className="px-2 py-1.5 text-end">{formatMs(lang, stats.p50_ms)}</td>
      <td className="px-2 py-1.5 text-end">{formatMs(lang, stats.p95_ms)}</td>
      <td className="px-2 py-1.5 text-end">{formatMs(lang, stats.p99_ms)}</td>
      <td className="px-2 py-1.5 text-end">{stats.status_200}</td>
      <td className="px-2 py-1.5 text-end">{stats.status_304}</td>
      <td className="px-2 py-1.5 text-end">{stats.status_other}</td>
      <td className="px-2 py-1.5 text-end">{stats.errors}</td>
      <td className="px-2 py-1.5 text-end">{formatPercent(lang, stats.error_rate)}</td>
      <td className="px-2 py-1.5 text-end whitespace-nowrap">{formatBytes(lang, stats.bytes_transferred)}</td>
      <td className="px-2 py-1.5 text-end">{enc.br ?? 0}</td>
      <td className="px-2 py-1.5 text-end">{enc.gzip ?? 0}</td>
      <td className="px-2 py-1.5 text-end">{enc.identity ?? 0}</td>
      <td className="px-2 py-1.5 text-end">{enc.other ?? 0}</td>
    </tr>
  )
}

function ResultView({ loadtest, onAgain }: { loadtest: PerformanceLoadtest; onAgain: () => void }) {
  const { t, lang } = useI18n()
  const result = loadtest.result
  if (loadtest.state === 'failed' || !result) {
    return (
      <div className="grid gap-4">
        <Notice kind="bad">
          <p role="alert">{loadtestErrorText(t, loadtest.error)}</p>
        </Notice>
        <div>
          <Button type="button" variant="outline" size="sm" onClick={onAgain}>
            {t('performance.loadtest.runAgain')}
          </Button>
        </div>
      </div>
    )
  }
  const rowLabel = (key: MessageKey) => t(key)
  return (
    <div className="grid gap-4">
      <Notice kind={result.overall.errors > 0 ? 'bad' : 'ok'}>
        {result.overall.errors > 0
          ? t('performance.loadtest.withErrors', { count: result.overall.errors, total: result.overall.count })
          : t('performance.loadtest.noErrors', { count: result.overall.count })}
      </Notice>
      {result.timed_out && <Notice kind="warn">{t('performance.loadtest.timedOut')}</Notice>}
      <dl className="grid divide-y border sm:grid-cols-3 sm:divide-x sm:divide-y-0 [&>div]:p-4">
        <div className="grid gap-0.5">
          <dt className="text-muted-foreground text-xs">{t('performance.loadtest.rps')}</dt>
          <dd className="text-2xl font-semibold tabular-nums">{formatRps(lang, result.overall.throughput_rps)}</dd>
        </div>
        <div className="grid gap-0.5">
          <dt className="text-muted-foreground text-xs">{t('performance.loadtest.p95')}</dt>
          <dd className="text-2xl font-semibold tabular-nums">{formatMs(lang, result.overall.p95_ms)}</dd>
        </div>
        <div className="grid gap-0.5">
          <dt className="text-muted-foreground text-xs">{t('performance.loadtest.errorRate')}</dt>
          <dd className="text-2xl font-semibold tabular-nums">{formatPercent(lang, result.overall.error_rate)}</dd>
        </div>
      </dl>
      <details className="group text-sm">
        <summary className="focus-visible:ring-ring/50 pointer-coarse:min-h-11 flex cursor-pointer list-none items-center gap-2 font-medium outline-none focus-visible:ring-[3px] [&::-webkit-details-marker]:hidden">
          <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 transition-transform group-open:rotate-90" />
          {t('performance.loadtest.details')}
        </summary>
        <div className="grid gap-3 pt-3">
          <p className="text-muted-foreground text-xs">
            {t('performance.loadtest.runInfo', { paths: result.path_count, duration: formatMs(lang, result.duration_ms) })}
          </p>
          <div className="overflow-x-auto overscroll-contain border">
            <table aria-label={t('performance.loadtest.details')} className="w-full min-w-[52rem] text-xs tabular-nums">
              <thead className="bg-muted/50 text-start">
                <tr>
                  <th scope="col" className="px-2 py-1.5 text-start font-medium">
                    {t('performance.loadtest.col.group')}
                  </th>
                  {(
                    [
                      'count',
                      'rps',
                      'avg',
                      'p50',
                      'p95',
                      'p99',
                      'status200',
                      'status304',
                      'other',
                      'errors',
                      'errorRate',
                      'downloaded',
                      'encBr',
                      'encGzip',
                      'encNone',
                      'encOther',
                    ] as const
                  ).map((col) => (
                    <th key={col} scope="col" className="px-2 py-1.5 text-end font-medium whitespace-nowrap">
                      {t(`performance.loadtest.col.${col}` as MessageKey)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y">
                <StatsRow label={rowLabel('performance.loadtest.row.overall')} stats={result.overall} lang={lang} />
                <StatsRow label={rowLabel('performance.loadtest.row.cold')} stats={result.cold} lang={lang} />
                <StatsRow label={rowLabel('performance.loadtest.row.warm')} stats={result.warm} lang={lang} />
                <StatsRow label={rowLabel('performance.loadtest.row.conditional')} stats={result.conditional} lang={lang} />
              </tbody>
            </table>
          </div>
          <p className="text-xs break-words">
            {result.origin.available ? (
              <>
                <span>{t('performance.loadtest.originCpu', { value: formatSeconds(lang, result.origin.cpu_seconds ?? 0) })}</span>
                {' · '}
                <span>{t('performance.loadtest.originMemory', { value: formatSignedBytes(lang, result.origin.rss_delta_bytes ?? 0) })}</span>
              </>
            ) : (
              <span className="text-muted-foreground">{t('performance.loadtest.originUnavailable')}</span>
            )}
          </p>
        </div>
      </details>
      <p className="text-muted-foreground text-xs">
        {t('performance.loadtest.lastTest', { date: formatDateTime(lang, loadtest.finished_at ?? loadtest.queued_at) })}
      </p>
      <div>
        <Button type="button" variant="outline" size="sm" onClick={onAgain}>
          {t('performance.loadtest.runAgain')}
        </Button>
      </div>
    </div>
  )
}

/** The bounded local load test, with presets first, advanced limits folded, and a short result. */
export function LoadTestSheet({
  siteId,
  display,
  open,
  onClose,
}: {
  siteId: string
  display?: string
  open: boolean
  onClose: () => void
}) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const perf = usePerformance(siteId, open)
  const data = perf.data
  const [preset, setPreset] = useState<PresetName>('light')
  const [requests, setRequests] = useState('')
  const [concurrency, setConcurrency] = useState('')
  const [maxSeconds, setMaxSeconds] = useState('')
  const [touched, setTouched] = useState({ requests: false, concurrency: false, maxSeconds: false })
  const [tried, setTried] = useState(false)
  const [configuring, setConfiguring] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<unknown>(null)

  const requestsError = numberProblem(t, requests, 1, 10000)
  const concurrencyError = numberProblem(t, concurrency, 1, 100)
  const maxSecondsError = numberProblem(t, maxSeconds, 1, 30)
  const running =
    submitting || !!data?.pending.loadtest || data?.loadtest?.state === 'queued' || data?.loadtest?.state === 'running'
  const hasFinished = !!data?.loadtest && (data.loadtest.state === 'done' || data.loadtest.state === 'failed')
  const showResult = !running && !configuring && hasFinished
  const showSetup = !running && !showResult

  function close() {
    if (submitting) return
    setConfiguring(false)
    setTried(false)
    setTouched({ requests: false, concurrency: false, maxSeconds: false })
    setSubmitError(null)
    onClose()
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setTried(true)
    setSubmitError(null)
    if (requestsError || concurrencyError || maxSecondsError) {
      setAdvancedOpen(true)
      return
    }
    const body: { preset: PresetName; requests?: number; concurrency?: number; max_seconds?: number } = { preset }
    if (requests.trim()) body.requests = Number(requests.trim())
    if (concurrency.trim()) body.concurrency = Number(concurrency.trim())
    if (maxSeconds.trim()) body.max_seconds = Number(maxSeconds.trim())
    setSubmitting(true)
    try {
      await performanceApi.loadtest(siteId, body)
      await qc.refetchQueries({ queryKey: keys.performance(siteId) })
      setConfiguring(false)
      setTried(false)
      setTouched({ requests: false, concurrency: false, maxSeconds: false })
      setSubmitError(null)
    } catch (err) {
      setSubmitError(err)
    } finally {
      setSubmitting(false)
    }
  }

  function again() {
    setPreset('light')
    setRequests('')
    setConcurrency('')
    setMaxSeconds('')
    setTried(false)
    setTouched({ requests: false, concurrency: false, maxSeconds: false })
    setSubmitError(null)
    setConfiguring(true)
  }

  const stateText = submitting
    ? t('performance.loadtest.starting')
    : data?.loadtest?.state === 'running'
      ? t('performance.loadtest.running')
      : t('performance.loadtest.queued')

  return (
    <StackableSheet
      open={open}
      onOpenChange={(next) => !next && close()}
      title={t('performance.loadtest.title')}
      subtitle={display}
      size="md"
      loading={open && perf.isPending}
      busy={running}
    >
      {perf.isError && (
        <div className="grid gap-3">
          <ErrorAlert message={errorMessage(t, perf.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void perf.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      )}
      {!perf.isPending && !perf.isError && (
        <div className="pb-5">
          <Steps step={running ? 2 : showResult ? 3 : 1} labels={[t('performance.loadtest.preset'), t('performance.loadtest.step.run'), t('performance.step.result')]} />
        </div>
      )}
      {!perf.isPending && !perf.isError && running && (
        <ToolRunning title={stateText} />
      )}
      {!perf.isPending && !perf.isError && showResult && data?.loadtest && (
        <ResultView loadtest={data.loadtest} onAgain={again} />
      )}
      {!perf.isPending && !perf.isError && showSetup && (
        <form noValidate className="grid gap-5" onSubmit={(e) => void submit(e)}>
          {submitError !== null && <ErrorAlert message={errorMessage(t, submitError)} />}
          <Notice>{t('performance.loadtest.note')}</Notice>
          <fieldset className="grid gap-2">
            <legend className="text-sm font-medium">{t('performance.loadtest.preset')}</legend>
            {presets.map((item) => (
              <label
                key={item.name}
                className="hover:bg-accent/40 pointer-coarse:min-h-11 flex cursor-pointer items-start gap-3 border p-3 text-sm has-checked:border-primary"
              >
                <input
                  type="radio"
                  name="loadtest-preset"
                  className="accent-primary mt-0.5 size-5 shrink-0"
                  value={item.name}
                  checked={preset === item.name}
                  disabled={submitting}
                  onChange={() => setPreset(item.name)}
                />
                <span className="grid gap-0.5">
                  <span className="font-medium">{t(item.label)}</span>
                  <span className="text-muted-foreground text-xs">{t(item.description)}</span>
                </span>
              </label>
            ))}
          </fieldset>
          <details className="group text-sm" open={advancedOpen} onToggle={(e) => setAdvancedOpen(e.currentTarget.open)}>
            <summary className="focus-visible:ring-ring/50 pointer-coarse:min-h-11 flex cursor-pointer list-none items-center gap-2 font-medium outline-none focus-visible:ring-[3px] [&::-webkit-details-marker]:hidden">
              <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 transition-transform group-open:rotate-90" />
              {t('performance.loadtest.advanced')}
            </summary>
            <div className="grid gap-3 pt-3">
              <p className="text-muted-foreground text-xs">{t('performance.loadtest.advancedHint')}</p>
              <div className="grid gap-3 sm:grid-cols-3">
                <Field
                  id="loadtest-requests"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={10000}
                  step={1}
                  label={t('performance.loadtest.requests')}
                  hint={t('performance.loadtest.range', { min: 1, max: 10000 })}
                  error={(touched.requests || tried) && requestsError ? requestsError : ''}
                  value={requests}
                  disabled={submitting}
                  onBlur={() => setTouched((current) => ({ ...current, requests: true }))}
                  onChange={(e) => setRequests(e.target.value)}
                />
                <Field
                  id="loadtest-concurrency"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={100}
                  step={1}
                  label={t('performance.loadtest.concurrency')}
                  hint={t('performance.loadtest.range', { min: 1, max: 100 })}
                  error={(touched.concurrency || tried) && concurrencyError ? concurrencyError : ''}
                  value={concurrency}
                  disabled={submitting}
                  onBlur={() => setTouched((current) => ({ ...current, concurrency: true }))}
                  onChange={(e) => setConcurrency(e.target.value)}
                />
                <Field
                  id="loadtest-max-seconds"
                  type="number"
                  inputMode="numeric"
                  min={1}
                  max={30}
                  step={1}
                  label={t('performance.loadtest.maxSeconds')}
                  hint={t('performance.loadtest.range', { min: 1, max: 30 })}
                  error={(touched.maxSeconds || tried) && maxSecondsError ? maxSecondsError : ''}
                  value={maxSeconds}
                  disabled={submitting}
                  onBlur={() => setTouched((current) => ({ ...current, maxSeconds: true }))}
                  onChange={(e) => setMaxSeconds(e.target.value)}
                />
              </div>
            </div>
          </details>
          <div className="flex flex-wrap justify-end gap-2">
            <Button type="button" variant="ghost" disabled={submitting} onClick={close}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={submitting}>
              {submitting && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
              {submitting ? t('performance.loadtest.starting') : t('performance.loadtest.start')}
            </Button>
          </div>
        </form>
      )}
    </StackableSheet>
  )
}
