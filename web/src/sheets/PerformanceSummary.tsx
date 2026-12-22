import { Gauge } from 'lucide-react'
import { usePerformance } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'
import { ToolRow } from '@/ui/tool'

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
  return <ToolRow icon={Gauge} tint="blue" title={t('performance.title')} description={text} onClick={onOpen} />
}
