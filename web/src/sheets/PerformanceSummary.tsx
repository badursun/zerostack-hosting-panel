import { Gauge } from 'lucide-react'
import { usePerformance } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'
import { ToolCell } from '@/ui/tool-grid'

/** The performance tool in the site grid: the optimize saving as its value, the state of the last
 * analysis as its hint. */
export function PerformanceSummary({ siteId, onOpen }: { siteId: string; onOpen: () => void }) {
  const { t, lang } = useI18n()
  const perf = usePerformance(siteId)
  const data = perf.data
  let hint: string
  if (data?.pending.analyze) hint = t('performance.summary.analyzing')
  else if (data?.pending.optimize) hint = t('performance.summary.optimizing')
  else if (data?.analysis) {
    const parts = [t('performance.summary.analyzed', { date: formatDateTime(lang, data.analysis.analyzed_at) })]
    if (data.optimization) {
      parts.push(
        data.optimization.result.savings_bytes > 0
          ? t('performance.summary.saved', { bytes: formatBytes(lang, data.optimization.result.savings_bytes) })
          : t('performance.summary.noSavings'),
      )
    }
    hint = parts.join(' · ')
  } else if (perf.isPending) hint = t('performance.summary.loading')
  else hint = t('performance.summary.notAnalyzed')
  const saved = data?.optimization?.result.savings_bytes ?? 0
  return (
    <ToolCell
      icon={Gauge}
      title={t('performance.title')}
      hint={hint}
      value={saved > 0 ? t('site.value.saved', { bytes: formatBytes(lang, saved) }) : undefined}
      onClick={onOpen}
    />
  )
}
