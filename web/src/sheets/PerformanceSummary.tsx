import { ChevronRight, Gauge } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { usePerformance } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'

/** One quiet line about the site's last analysis and optimize outcome, opening the sheet. */
export function PerformanceSummary({ siteId, onOpen }: { siteId: string; onOpen: () => void }) {
  const { t, lang } = useI18n()
  const perf = usePerformance(siteId)
  const data = perf.data
  let text: string
  if (data?.pending.analyze) text = t('performance.summary.analyzing')
  else if (data?.pending.optimize) text = t('performance.summary.optimizing')
  else if (data?.analysis) {
    const parts = [t('performance.summary.analyzed', { date: formatDateTime(lang, data.analysis.analyzed_at) })]
    if (data.optimization) {
      parts.push(
        data.optimization.result.savings_bytes > 0
          ? t('performance.summary.saved', { bytes: formatBytes(lang, data.optimization.result.savings_bytes) })
          : t('performance.summary.noSavings'),
      )
    }
    text = parts.join(' · ')
  } else if (perf.isPending) text = t('performance.summary.loading')
  else text = t('performance.summary.notAnalyzed')
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border p-3 text-sm">
      <span className="flex min-w-0 items-center gap-3">
        <span className="bg-primary/10 text-primary flex size-10 shrink-0 items-center justify-center rounded-lg">
          <Gauge aria-hidden="true" className="size-5" />
        </span>
        <span className="grid min-w-0 gap-0.5">
          <span className="font-medium">{t('performance.title')}</span>
          <span className="text-muted-foreground text-xs break-words">{text}</span>
        </span>
      </span>
      <Button type="button" variant="outline" size="sm" className="w-fit max-sm:w-full" onClick={onOpen}>
        {t('performance.open')}
        <ChevronRight aria-hidden="true" />
      </Button>
    </div>
  )
}
