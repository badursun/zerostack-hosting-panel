import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n/provider'
import { Notice } from '@/ui/notice'

/** An inline notice shown by a form whose save hit a newer state. The local input stays. */
export function ConflictNotice({
  changes,
  onReload,
  onApplyMine,
  busy = false,
}: {
  /** Human-readable descriptions of what changed elsewhere since this tab opened. */
  changes: string[]
  onReload: () => void
  /** Offered when the local change can be applied on top of the newer state (merge). */
  onApplyMine?: () => void
  busy?: boolean
}) {
  const { t } = useI18n()
  return (
    <Notice kind="warn">
      <p role="alert" className="font-medium">
        {t('conflict.title')}
      </p>
      <p className="text-sm">{t('conflict.explain')}</p>
      {changes.length > 0 && (
        <div className="grid gap-1 text-xs">
          <span className="font-medium">{t('conflict.changed')}</span>
          <ul className="list-disc ps-5">
            {changes.map((c, i) => (
              <li key={i} className="break-words">
                {c}
              </li>
            ))}
          </ul>
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" variant="outline" disabled={busy} onClick={onReload}>
          {t('conflict.loadCurrent')}
        </Button>
        {onApplyMine && (
          <Button type="button" size="sm" disabled={busy} onClick={onApplyMine}>
            {t('conflict.applyMine')}
          </Button>
        )}
      </div>
    </Notice>
  )
}
