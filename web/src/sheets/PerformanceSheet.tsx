import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Activity, Braces, ChevronRight, CircleAlert, File, FileArchive, FileCheck2, FileCode2, FileText, Film, History, Images, Info, OctagonAlert, Palette, ScanSearch, ShieldCheck, Timer, Type, Zap } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { keys, performanceApi, usePerformance } from '@/api/hooks'
import type { PerformanceAnalysis, Site, SitePerformance } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'
import { analysisFindings, formatMs, problemCount, type Finding, type FindingLevel } from '@/lib/performance'
import { ErrorAlert } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { AmountBars, ToolIntro, ToolList, ToolRow, ToolRunning } from '@/ui/tool'
import { ImagesSheet } from './ImagesSheet'
import { MinifySheet } from './MinifySheet'
import { LoadTestSheet } from './LoadTestSheet'

const PAGE_SIZE = 50

type Tool = 'analysis' | 'images' | 'minify' | 'optimize' | 'loadtest'

/** The tools for a faster site, each in its own sheet. The one that makes sense next is marked. */
export function PerformanceSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const perf = usePerformance(site.id, open)
  const data = perf.data
  const [tool, setTool] = useState<Tool | null>(null)
  const display = site.domains.find((d) => d.primary)?.display
  const back = () => setTool(null)
  const close = () => {
    back()
    onClose()
  }

  const next: Tool | null = !data ? null : !data.analysis ? 'analysis' : !data.images ? 'images' : !data.optimization ? 'optimize' : !data.loadtest ? 'loadtest' : null
  type State = React.ComponentProps<typeof ToolRow>['state']
  const state = (name: Tool, running: boolean, failed: boolean | undefined, result: State): State => {
    if (running) return { kind: 'info', text: t('performance.state.running') }
    if (failed) return { kind: 'bad', text: t('performance.state.failed') }
    return result ?? (next === name ? { kind: 'info', text: t('performance.state.next') } : undefined)
  }
  const problems = data?.analysis ? problemCount(analysisFindings(t, lang, data.analysis.result)) : 0
  const saved = data?.optimization?.result.savings_bytes ?? 0
  const load = data?.loadtest

  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && close()} title={t('performance.title')} subtitle={display} size="lg" loading={open && perf.isPending}>
      {perf.isError && (
        <div className="grid gap-3">
          <ErrorAlert message={errorMessage(t, perf.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void perf.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      )}
      {data && !perf.isError && (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
          <ToolList>
            <ToolRow
              icon={ScanSearch}
              tint="blue"
              title={t('performance.analysis.title')}
              description={t('performance.analysis.desc')}
              state={state(
                'analysis',
                data.pending.analyze,
                data.failed?.analyze,
                data.analysis ? (problems ? { kind: 'warn', text: t('performance.state.problems', { count: problems }) } : { kind: 'ok', text: t('performance.state.noProblems') }) : undefined,
              )}
              onClick={() => setTool('analysis')}
            />
            <ToolRow
              icon={Images}
              tint="amber"
              title={t('images.title')}
              description={t('images.desc')}
              state={state(
                'images',
                !!data.pending.images,
                data.failed?.images,
                data.images && (data.images.result.converted > 0 || data.images.result.generation >= site.generation)
                  ? { kind: 'ok', text: data.images.result.converted > 0 ? t('performance.state.saved', { bytes: formatBytes(lang, data.images.result.before_bytes - data.images.result.after_bytes) }) : t('performance.state.optimal') }
                  : undefined,
              )}
              onClick={() => setTool('images')}
            />
            <ToolRow
              icon={FileCode2}
              tint="blue"
              title={t('minify.title')}
              description={t('minify.desc')}
              state={state(
                'minify',
                !!data.pending.minify,
                data.failed?.minify,
                data.minify_enabled
                  ? {
                      kind: 'ok',
                      text:
                        data.minify && data.minify.result.enabled && data.minify.result.generation >= site.generation && data.minify.result.before_bytes > data.minify.result.after_bytes
                          ? t('performance.state.saved', { bytes: formatBytes(lang, data.minify.result.before_bytes - data.minify.result.after_bytes) })
                          : t('minify.state.on'),
                    }
                  : undefined,
              )}
              onClick={() => setTool('minify')}
            />
            <ToolRow
              icon={Zap}
              tint="violet"
              title={t('performance.optimize.title')}
              description={t('performance.optimize.desc')}
              state={state(
                'optimize',
                data.pending.optimize,
                data.failed?.optimize,
                data.optimization ? { kind: 'ok', text: saved > 0 ? t('performance.state.saved', { bytes: formatBytes(lang, saved) }) : t('performance.state.optimal') } : undefined,
              )}
              onClick={() => setTool('optimize')}
            />
            <ToolRow
              icon={Activity}
              tint="emerald"
              title={t('performance.loadtest.title')}
              description={t('performance.loadtest.desc')}
              state={state(
                'loadtest',
                data.pending.loadtest || load?.state === 'queued' || load?.state === 'running',
                load?.state === 'failed',
                load?.result ? { kind: load.result.overall.errors > 0 ? 'warn' : 'ok', text: formatMs(lang, load.result.overall.p95_ms) } : undefined,
              )}
              onClick={() => setTool('loadtest')}
            />
          </ToolList>
          <AnalysisSheet site={site} data={data} open={open && tool === 'analysis'} onClose={back} next={next === 'images' || next === 'optimize' ? next : null} onNext={setTool} />
          <ImagesSheet site={site} data={data} open={open && tool === 'images'} onClose={back} />
          <MinifySheet site={site} data={data} open={open && tool === 'minify'} onClose={back} />
          <OptimizeSheet site={site} data={data} open={open && tool === 'optimize'} onClose={back} />
          <LoadTestSheet siteId={site.id} display={display} open={open && tool === 'loadtest'} onClose={back} />
        </div>
      )}
    </StackableSheet>
  )
}

/** Starts a job and shows its state at once. */
function useStart(siteId: string, start: (id: string) => Promise<unknown>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async () => {
      await start(siteId)
      await qc.refetchQueries({ queryKey: keys.performance(siteId) })
    },
  })
}

const levels: Record<FindingLevel, { Icon: typeof Info; color: string; title: MessageKey }> = {
  bad: { Icon: OctagonAlert, color: 'text-[var(--status-bad-fg)]', title: 'performance.level.bad' },
  warn: { Icon: CircleAlert, color: 'text-[var(--status-warn-fg)]', title: 'performance.level.warn' },
  info: { Icon: Info, color: 'text-muted-foreground', title: 'performance.level.info' },
}

function AnalysisSheet({ site, data, open, onClose, next, onNext }: { site: Site; data: SitePerformance; open: boolean; onClose: () => void; next: 'images' | 'optimize' | null; onNext: (tool: Tool) => void }) {
  const { t, lang } = useI18n()
  const run = useStart(site.id, performanceApi.analyze)
  const [shown, setShown] = useState<Finding | null>(null)
  const [showing, setShowing] = useState(false)
  const running = run.isPending || data.pending.analyze
  const result = data.analysis?.result
  const findings = result ? analysisFindings(t, lang, result) : []
  const start = () => run.mutate()
  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => {
        if (o) return
        setShowing(false)
        onClose()
      }}
      title={t('performance.analysis.title')}
      size="md"
      busy={running}
      footer={
        running ? undefined : result ? (
          <>
            <Button type="button" variant="outline" disabled={data.pending.optimize} onClick={start}>
              {t('performance.analysis.again')}
            </Button>
            {next && (
              <Button type="button" onClick={() => onNext(next)}>
                {t(next === 'images' ? 'performance.nextImages' : 'performance.nextOptimize')}
                <ChevronRight aria-hidden="true" />
              </Button>
            )}
          </>
        ) : (
          <Button type="button" disabled={data.pending.optimize} onClick={start}>
            {t('performance.analysis.run')}
          </Button>
        )
      }
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
        {run.isError && <ErrorAlert message={errorMessage(t, run.error)} />}
        {!running && data.quarantined?.analyze && (
          <Notice kind="bad">
            <p role="alert">{t('performance.analysis.quarantined')}</p>
          </Notice>
        )}
        {!running && !data.quarantined?.analyze && data.failed?.analyze && (
          <Notice kind="bad">
            <p role="alert">{t('performance.analysis.failed')}</p>
          </Notice>
        )}
        {running ? (
          <ToolRunning title={t('performance.analysis.progress')} hint={t('performance.analysis.progressHint')} />
        ) : !result ? (
          <ToolIntro
            icon={ScanSearch}
            tint="blue"
            title={t('performance.analysis.intro')}
            facts={[
              { icon: ShieldCheck, text: t('performance.analysis.fact.safe') },
              { icon: Timer, text: t('performance.analysis.fact.time') },
            ]}
          />
        ) : (
          <>
            <section aria-label={t('performance.download')} className="grid gap-3 border p-4">
              <AmountBars
                before={{ label: t('performance.download.source'), text: formatBytes(lang, result.source_bytes), value: result.source_bytes }}
                after={{ label: t('performance.download.now'), text: formatBytes(lang, result.transfer_bytes), value: result.transfer_bytes }}
              />
              <p className="text-muted-foreground text-xs">{t('performance.download.files', { count: result.files, date: formatDateTime(lang, data.analysis?.analyzed_at ?? 0) })}</p>
            </section>
            {result.reference_scan_limited && (
              <Notice kind="warn">
                {t('performance.analysis.scanLimited', { count: result.references_scanned ?? 0 })}
              </Notice>
            )}
            <FileMap result={result} />
            {problemCount(findings) === 0 && <Notice kind="ok">{t('performance.findings.none')}</Notice>}
            {(['bad', 'warn', 'info'] as const).map((level) => {
              const list = findings.filter((f) => f.level === level)
              const { Icon, color, title } = levels[level]
              return (
                list.length > 0 && (
                  <section key={level} aria-label={t(title)} className="grid gap-2">
                    <h3 className="text-muted-foreground text-xs font-medium tracking-wide uppercase">{t(title)}</h3>
                    <ul className="divide-y border">
                      {list.map((finding) => (
                        <li key={finding.id}>
                          <button
                            type="button"
                            onClick={() => {
                              setShown(finding)
                              setShowing(true)
                            }}
                            className="hover:bg-accent/60 focus-visible:bg-accent flex min-h-12 w-full items-center gap-3 px-3 py-2.5 text-start text-sm outline-none"
                          >
                            <Icon aria-hidden="true" className={`size-5 shrink-0 ${color}`} />
                            <span className="min-w-0 flex-1 font-medium">{finding.title}</span>
                            <span className="text-muted-foreground text-xs tabular-nums">{t('performance.finding.count', { count: finding.items.length })}</span>
                            <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
                          </button>
                        </li>
                      ))}
                    </ul>
                  </section>
                )
              )
            })}
          </>
        )}
      </div>
      <StackableSheet open={open && showing} onOpenChange={setShowing} title={shown?.title ?? ''} size="md">
        {shown && <FindingView key={shown.id} finding={shown} />}
      </StackableSheet>
    </StackableSheet>
  )
}

const kindIcons = { pages: FileText, styles: Palette, scripts: Braces, images: Images, fonts: Type, media: Film, other: File } as const

/** What the site is made of, and its heaviest pages. */
function FileMap({ result }: { result: PerformanceAnalysis }) {
  const { t, lang } = useI18n()
  const kinds = result.kinds ?? []
  const pages = result.heaviest_pages ?? []
  const most = Math.max(1, ...kinds.map((k) => k.transfer))
  const heading = 'text-muted-foreground text-xs font-medium tracking-wide uppercase'
  if (kinds.length === 0) return null
  return (
    <>
      <section aria-label={t('performance.map')} className="grid gap-2">
        <h3 className={heading}>{t('performance.map')}</h3>
        <ul className="divide-y border text-sm">
          {kinds.map((k) => {
            const kind = k.kind in kindIcons ? (k.kind as keyof typeof kindIcons) : 'other'
            const Icon = kindIcons[kind]
            return (
              <li key={k.kind} className="grid grid-cols-[1.25rem_minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 px-3 py-2.5">
                <Icon aria-hidden="true" className="text-muted-foreground size-5" />
                <span className="font-medium">
                  {t(`performance.kind.${kind}`)} <span className="text-muted-foreground text-xs font-normal tabular-nums">{k.files}</span>
                </span>
                <span className="text-xs font-medium tabular-nums">{formatBytes(lang, k.transfer)}</span>
                <svg aria-hidden="true" viewBox="0 0 100 2" preserveAspectRatio="none" className="text-foreground/60 col-start-2 col-end-4 h-1 w-full">
                  <rect width="100" height="2" className="text-muted fill-current" />
                  <rect width={Math.max(1, (k.transfer / most) * 100)} height="2" fill="currentColor" />
                </svg>
              </li>
            )
          })}
        </ul>
      </section>
      {pages.length > 0 && (
        <section aria-label={t('performance.heaviest')} className="grid gap-2">
          <h3 className={heading}>{t('performance.heaviest')}</h3>
          <ul className="divide-y border text-sm">
            {pages.slice(0, 5).map((page) => (
              <li key={page.path} className="flex items-center gap-3 px-3 py-2">
                <span className="min-w-0 flex-1 font-medium break-all">{page.path}</span>
                <span className="text-muted-foreground text-xs tabular-nums">{t('performance.finding.count', { count: page.files })}</span>
                <span className="text-xs font-medium tabular-nums">{formatBytes(lang, page.transfer)}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </>
  )
}

/** One kind of finding: what to do about it, where, and the files it is about. */
function FindingView({ finding }: { finding: Finding }) {
  const { t } = useI18n()
  const { open } = useSheetNav()
  const [page, setPage] = useState(0)
  const pages = Math.max(1, Math.ceil(finding.items.length / PAGE_SIZE))
  const items = finding.items.slice(page * PAGE_SIZE, (page + 1) * PAGE_SIZE)
  const place = finding.place
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <Notice kind={finding.level}>
        <p>{finding.fix}</p>
        {place && (
          <Button type="button" variant="outline" size="sm" className="text-foreground mt-1 w-fit" onClick={() => open({ panel: place })}>
            {t(place === 'redirects' ? 'performance.goRedirects' : 'performance.goFiles')}
            <ChevronRight aria-hidden="true" />
          </Button>
        )}
      </Notice>
      <ul aria-label={finding.title} className="divide-y border text-xs">
        {items.map((item) => (
          <li key={item.key} className="grid min-w-0 gap-0.5 px-3 py-2">
            <span className="min-w-0 font-medium break-all">{item.title}</span>
            {item.detail && <span className="text-muted-foreground break-all tabular-nums">{item.detail}</span>}
          </li>
        ))}
      </ul>
      {finding.items.length >= 100 && <p className="text-muted-foreground text-xs">{t('performance.finding.capped')}</p>}
      {pages > 1 && (
        <nav aria-label={t('pager.label')} className="flex items-center justify-between gap-2">
          <Button type="button" variant="outline" size="sm" disabled={page === 0} onClick={() => setPage(page - 1)}>
            {t('pager.previous')}
          </Button>
          <span role="status" className="text-muted-foreground text-xs tabular-nums">
            {t('performance.pageOf', { page: page + 1, total: pages })}
          </span>
          <Button type="button" variant="outline" size="sm" disabled={page >= pages - 1} onClick={() => setPage(page + 1)}>
            {t('pager.next')}
          </Button>
        </nav>
      )}
    </div>
  )
}

/** What will happen → it happens → what it brought. */
function OptimizeSheet({ site, data, open, onClose }: { site: Site; data: SitePerformance; open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  const run = useStart(site.id, performanceApi.optimize)
  const [again, setAgain] = useState(false)
  const running = run.isPending || data.pending.optimize
  const failed = !running && (run.isError || !!data.failed?.optimize)
  const done = data.optimization
  const step = running ? 2 : done && !again && !failed ? 3 : 1
  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => {
        if (o) return
        setAgain(false)
        onClose()
      }}
      title={t('performance.optimize.title')}
      size="md"
      busy={running}
      footer={
        step === 1 ? (
          <Button type="button" disabled={data.pending.analyze} onClick={() => run.mutate(undefined, { onSuccess: () => setAgain(false) })}>
            {t('performance.optimize.confirm')}
          </Button>
        ) : step === 3 ? (
          <>
            <Button type="button" variant="outline" onClick={() => setAgain(true)}>
              {t('performance.optimize.again')}
            </Button>
            <Button type="button" onClick={onClose}>
              {t('common.done')}
            </Button>
          </>
        ) : undefined
      }
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        <Steps step={step} labels={[t('performance.step.what'), t('performance.optimize.title'), t('performance.step.result')]} />
        {failed && (
          <Notice kind="bad">
            <p role="alert">{run.isError ? errorMessage(t, run.error) : t('performance.optimize.failed')}</p>
          </Notice>
        )}
        {step === 1 && (
          <ToolIntro
            icon={Zap}
            tint="violet"
            title={t('performance.optimize.intro')}
            facts={[
              { icon: FileArchive, text: t('performance.optimize.fact.copies') },
              { icon: FileCheck2, text: t('performance.optimize.fact.originals') },
              { icon: History, text: t('performance.optimize.fact.release') },
            ]}
          />
        )}
        {step === 2 && <ToolRunning title={t('performance.optimize.running')} hint={t('performance.optimize.runningHint')} />}
        {step === 3 && done && (
          <>
            <div role="status">
              <Notice kind={done.result.savings_bytes > 0 ? 'ok' : 'info'}>
                {done.result.savings_bytes > 0 ? t('performance.optimize.saved', { savings: formatBytes(lang, done.result.savings_bytes) }) : t('performance.optimize.noSavings')}
              </Notice>
            </div>
            <section aria-label={t('performance.download')} className="grid gap-3 border p-4">
              <AmountBars
                before={{ label: t('change.now'), text: formatBytes(lang, done.result.before_transfer_bytes), value: done.result.before_transfer_bytes }}
                after={{ label: t('change.after'), text: formatBytes(lang, done.result.after_transfer_bytes), value: done.result.after_transfer_bytes }}
              />
              <p className="text-muted-foreground text-xs">
                {t('performance.optimize.meta', { generation: done.result.generation, files: done.result.files, date: formatDateTime(lang, done.optimized_at) })}
              </p>
            </section>
          </>
        )}
      </div>
    </StackableSheet>
  )
}
