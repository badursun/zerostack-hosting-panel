import { CircleArrowUp } from 'lucide-react'
import { Link } from 'react-router'
import { useUpdateInfo } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'

/** A quiet sign in the header when a newer signed release is offered; links to the update page. */
export function UpdateIndicator() {
  const { t } = useI18n()
  const update = useUpdateInfo()
  const version = update.data?.available ? update.data.release.version : ''
  if (!version) return null
  return (
    <Link
      to="/settings/update"
      aria-label={t('update.headerLabel', { version })}
      className="focus-visible:ring-ring/50 text-muted-foreground hover:text-foreground pointer-coarse:min-h-11 ms-auto inline-flex min-h-9 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs outline-none focus-visible:ring-[3px]"
    >
      <CircleArrowUp aria-hidden="true" className="text-primary size-4 shrink-0" />
      <span className="hidden sm:inline">{t('update.headerText')}</span>
      <span className="font-mono tabular-nums">{version}</span>
    </Link>
  )
}
