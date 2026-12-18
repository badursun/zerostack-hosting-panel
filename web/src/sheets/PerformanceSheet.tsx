import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ChevronDown, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, performanceApi, usePerformance } from '@/api/hooks'
import type { PerformanceAnalysis, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cn } from '@/lib/utils'
import { formatBytes, formatDateTime } from '@/lib/format'
import { analysisFindings, type Finding } from '@/lib/performance'
import { ErrorAlert, Section } from '@/ui/form'
import { LoadTestSheet } from './LoadTestSheet'

const PAGE_SIZE = 50

/** One finding kind with its advice; clicking opens the paginated list of affected files. */
function FindingRow({ finding }: { finding: Finding }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [page, setPage] = useState(0)
  const pages = Math.max(1, Math.ceil(finding.items.length / PAGE_SIZE))
  const current = Math.min(page, pages - 1)
  const items = finding.items.slice(current * PAGE_SIZE, (current + 1) * PAGE_SIZE)
  return (
    <li>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className="hover:bg-accent/40 focus-visible:ring-ring/50 pointer-coarse:min-h-11 flex w-full items-start gap-3 px-1 py-3 text-start outline-none focus-visible:ring-[3px]"
      >
        <span className="grid min-w-0 flex-1 gap-0.5">
          <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
            <span className="text-sm font-medium break-words">{finding.title}</span>
            <span className="text-muted-foreground text-xs tabular-nums">
              {t('performance.finding.count', { count: finding.items.length })}
            </span>
          </span>
          <span className="text-muted-foreground text-xs break-words">{finding.fix}</span>
        </span>
        <ChevronDown
          aria-hidden="true"
          className={cn('text-muted-foreground mt-0.5 size-4 shrink-0 transition-transform', open && 'rotate-180')}
        />
      </button>
      {open && (
        <div className="grid gap-2 px-1 pb-3">
          <ul className="grid gap-1.5 border-t pt-2">
            {items.map((item) => (
              <li key={item.key} className="grid min-w-0 gap-0.5 text-xs sm:grid-cols-[minmax(0,1fr)_auto] sm:items-baseline sm:gap-3">
                <span className="min-w-0 break-all">{item.title}</span>
                {item.detail && <span className="text-muted-foreground break-all tabular-nums sm:text-end">{item.detail}</span>}
              </li>
            ))}
          </ul>
          {finding.items.length >= 100 && <p className="text-muted-foreground text-xs">{t('performance.finding.capped')}</p>}
          {pages > 1 && (
            <nav aria-label={t('pager.label')} className="flex items-center justify-between gap-2 border-t pt-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={current === 0}
                onClick={() => setPage(current - 1)}
              >
                {t('pager.previous')}
              </Button>
              <span role="status" className="text-muted-foreground text-xs tabular-nums">
                {t('performance.pageOf', { page: current + 1, total: pages })}
              </span>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={current >= pages - 1}
                onClick={() => setPage(current + 1)}
              >
                {t('pager.next')}
              </Button>
            </nav>
          )}
        </div>
      )}
    </li>
  )
}

function AnalysisBody({ analysis, lang }: { analysis: PerformanceAnalysis; lang: 'en' | 'tr' }) {
  const { t } = useI18n()
  const findings = analysisFindings(t, lang, analysis)
  return (
    <div className="grid gap-4">
      <div className="grid gap-1">
        <p className="text-sm font-medium break-words">
          {t('performance.summary.transfer', {
            count: analysis.files,
            source: formatBytes(lang, analysis.source_bytes),
            transfer: formatBytes(lang, analysis.transfer_bytes),
          })}
        </p>
        <p className="text-muted-foreground text-xs break-words">
          {t('performance.summary.cache', { immutable: analysis.immutable_files, revalidate: analysis.revalidate_files })}
        </p>
      </div>
      {findings.length > 0 ? (
        <div className="grid gap-2">
          <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t('performance.findings.title')}</h3>
          <ul className="divide-y border-y">
            {findings.map((finding) => (
              <FindingRow key={finding.id} finding={finding} />
            ))}
          </ul>
        </div>
      ) : (
        <p className="text-muted-foreground text-sm">{t('performance.findings.none')}</p>
      )}
    </div>
  )
}

function ProgressRow({ title, hint }: { title: string; hint?: string }) {
  return (
    <div role="status" className="bg-muted/50 flex items-center gap-3 border p-3 text-sm">
      <RefreshCw aria-hidden="true" className="text-primary size-5 shrink-0 animate-spin motion-reduce:animate-none" />
      <span className="grid min-w-0 gap-0.5">
        <span className="font-medium">{title}</span>
        {hint && <span className="text-muted-foreground text-xs">{hint}</span>}
      </span>
    </div>
  )
}

/** Analysis, its advice, Optimize and the load-test entry, in the site's own stacked sheet. */
export function PerformanceSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const perf = usePerformance(site.id, open)
  const data = perf.data
  const [analyzeBusy, setAnalyzeBusy] = useState(false)
  const [optimizeBusy, setOptimizeBusy] = useState(false)
  const [optimizeConfirm, setOptimizeConfirm] = useState(false)
  const [analyzeError, setAnalyzeError] = useState<unknown>(null)
  const [optimizeError, setOptimizeError] = useState<unknown>(null)
  const [loadtestOpen, setLoadtestOpen] = useState(false)
  const display = site.domains.find((d) => d.primary)?.display

  const analyzePending = !!data?.pending.analyze || analyzeBusy
  const optimizePending = !!data?.pending.optimize || optimizeBusy
  const analysis = data?.analysis
  const optimization = data?.optimization

  function close() {
    setOptimizeConfirm(false)
    setLoadtestOpen(false)
    onClose()
  }

  async function runAnalyze() {
    setAnalyzeError(null)
    setAnalyzeBusy(true)
    try {
      await performanceApi.analyze(site.id)
      await qc.refetchQueries({ queryKey: keys.performance(site.id) })
    } catch (err) {
      setAnalyzeError(err)
    } finally {
      setAnalyzeBusy(false)
    }
  }

  async function runOptimize() {
    setOptimizeError(null)
    setOptimizeConfirm(false)
    setOptimizeBusy(true)
    try {
      await performanceApi.optimize(site.id)
      await qc.refetchQueries({ queryKey: keys.performance(site.id) })
    } catch (err) {
      setOptimizeError(err)
    } finally {
      setOptimizeBusy(false)
    }
  }

  return (
    <StackableSheet
      open={open}
      onOpenChange={(next) => !next && close()}
      title={t('performance.title')}
      subtitle={display}
      size="lg"
      loading={open && perf.isPending}
    >
      {perf.isError && (
        <div className="grid gap-3">
          <ErrorAlert message={errorMessage(t, perf.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void perf.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      )}
      {!perf.isPending && !perf.isError && data && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-7">
          <Section
            title={t('performance.analysis.title')}
            action={
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={analyzePending || optimizePending}
                onClick={() => void runAnalyze()}
              >
                {analyzePending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
                {analyzePending
                  ? t('performance.analysis.running')
                  : analysis
                    ? t('performance.analysis.again')
                    : t('performance.analysis.run')}
              </Button>
            }
          >
            {analyzeError !== null && <ErrorAlert message={errorMessage(t, analyzeError)} />}
            {!analyzePending && data.failed?.analyze && <ErrorAlert message={t('performance.analysis.failed')} />}
            {analyzePending && (
              <ProgressRow title={t('performance.analysis.progress')} hint={t('performance.analysis.progressHint')} />
            )}
            {analysis ? (
              <div className="grid gap-2">
                <p className="text-muted-foreground text-xs break-words">
                  {t('performance.summary.analyzedAt', { date: formatDateTime(lang, analysis.analyzed_at) })}
                </p>
                <AnalysisBody analysis={analysis.result} lang={lang} />
              </div>
            ) : (
              !analyzePending && <p className="text-muted-foreground text-sm">{t('performance.analysis.empty')}</p>
            )}
          </Section>

          <Section title={t('performance.optimize.title')}>
            {optimizeError !== null && <ErrorAlert message={errorMessage(t, optimizeError)} />}
            {!optimizePending && data.failed?.optimize && <ErrorAlert message={t('performance.optimize.failed')} />}
            {optimizePending ? (
              <ProgressRow title={t('performance.optimize.running')} hint={t('performance.optimize.runningHint')} />
            ) : optimizeConfirm ? (
              <div className="bg-muted/50 grid gap-3 border p-3 text-sm">
                <p className="font-medium">{t('performance.optimize.confirmTitle')}</p>
                <p className="text-muted-foreground text-xs break-words">{t('performance.optimize.confirmBody')}</p>
                <div className="flex flex-wrap justify-end gap-2">
                  <Button type="button" variant="ghost" onClick={() => setOptimizeConfirm(false)}>
                    {t('common.cancel')}
                  </Button>
                  <Button type="button" onClick={() => void runOptimize()}>
                    {t('performance.optimize.confirm')}
                  </Button>
                </div>
              </div>
            ) : (
              <div className="flex flex-wrap items-center gap-3">
                <p className="text-muted-foreground min-w-0 flex-1 text-xs break-words">{t('performance.optimize.desc')}</p>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="w-fit max-sm:w-full"
                  disabled={analyzePending}
                  onClick={() => setOptimizeConfirm(true)}
                >
                  {optimization ? t('performance.optimize.again') : t('performance.optimize.run')}
                </Button>
              </div>
            )}
            {optimization && !optimizePending && (
              <div role="status" className="grid gap-1 border p-3 text-sm">
                <p className="font-medium break-words">
                  {optimization.result.savings_bytes > 0
                    ? t('performance.optimize.saved', {
                        before: formatBytes(lang, optimization.result.before_transfer_bytes),
                        after: formatBytes(lang, optimization.result.after_transfer_bytes),
                        savings: formatBytes(lang, optimization.result.savings_bytes),
                      })
                    : t('performance.optimize.noSavings', {
                        before: formatBytes(lang, optimization.result.before_transfer_bytes),
                        after: formatBytes(lang, optimization.result.after_transfer_bytes),
                      })}
                </p>
                <p className="text-muted-foreground text-xs break-words">
                  {t('performance.optimize.meta', {
                    generation: optimization.result.generation,
                    files: optimization.result.files,
                    date: formatDateTime(lang, optimization.optimized_at),
                  })}
                </p>
              </div>
            )}
          </Section>

          <Section title={t('performance.loadtest.title')}>
            <div className="flex flex-wrap items-center gap-3">
              <p className="text-muted-foreground min-w-0 flex-1 text-xs break-words">{t('performance.loadtest.desc')}</p>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="w-fit max-sm:w-full"
                onClick={() => setLoadtestOpen(true)}
              >
                {t('performance.loadtest.open')}
              </Button>
            </div>
          </Section>

          <LoadTestSheet siteId={site.id} display={display} open={loadtestOpen} onClose={() => setLoadtestOpen(false)} />
        </div>
      )}
    </StackableSheet>
  )
}
