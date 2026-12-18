import { useState } from 'react'
import { useAudit } from '@/api/hooks'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { auditActionLabel } from '@/lib/audit'
import { formatDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { ErrorAlert, Select } from '@/ui/form'
import { PageHeader } from '@/ui/page'

const groups = ['', 'auth.', 'site.', 'file.'] as const

export function AuditPage() {
  const { t, lang } = useI18n()
  const [action, setAction] = useState<(typeof groups)[number]>('')
  const audit = useAudit(action)
  return (
    <>
      <PageHeader
        title={t('audit.title')}
        description={t('audit.subtitle')}
        actions={
        <Select aria-label={t('audit.filter')} value={action} onChange={(e) => setAction(e.target.value as typeof action)}>
          <option value="">{t('audit.filter.all')}</option>
          <option value="auth.">{t('audit.filter.auth')}</option>
          <option value="site.">{t('audit.filter.sites')}</option>
          <option value="file.">{t('audit.filter.files')}</option>
        </Select>
        }
      />
      {audit.isError && <ErrorAlert message={errorMessage(t, audit.error)} />}
      {!audit.isError && (
        <Card className="gap-0 overflow-hidden py-0">
          <ul className="divide-y" aria-busy={audit.isPending || undefined}>
            {audit.isPending
              ? [0, 1, 2].map((i) => (
                  <li key={i} className="px-3 py-3">
                    <Skeleton className="h-5 w-full" />
                  </li>
                ))
              : (audit.data ?? []).map((e) => (
                  <li key={e.id} className="grid gap-1 px-3 py-2.5 text-sm sm:grid-cols-[11rem_1fr_auto] sm:items-baseline sm:gap-3">
                    <span className="text-muted-foreground whitespace-nowrap">{formatDateTime(lang, e.at)}</span>
                    <span className="min-w-0">
                      <span className="font-medium">{auditActionLabel(t, e.action)}</span>
                      {e.target && <span className="text-muted-foreground ms-2 break-all">{e.target}</span>}
                      {typeof e.details.path === 'string' && <span className="text-muted-foreground ms-2 break-all">{e.details.path}</span>}
                    </span>
                    <span className={cn('text-xs', e.result === 'ok' ? 'text-muted-foreground' : 'text-destructive')}>
                      {t(e.result === 'ok' ? 'audit.result.ok' : e.result === 'denied' ? 'audit.result.denied' : 'audit.result.failed')} · {e.ip}
                    </span>
                  </li>
                ))}
            {audit.isSuccess && audit.data.length === 0 && <li className="text-muted-foreground p-6 text-center text-sm">{t('audit.empty')}</li>}
          </ul>
        </Card>
      )}
    </>
  )
}
