import { Copy } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n/provider'
import { useToast } from './toast'

/** A value to paste elsewhere, with a copy button. */
export function Copyable({ label, value }: { label: string; value: string }) {
  const { t } = useI18n()
  const toast = useToast()
  return (
    <div className="grid gap-1">
      <span className="text-muted-foreground text-xs">{label}</span>
      <div className="flex items-start gap-2">
        <code className="bg-muted min-w-0 flex-1 rounded-md px-2 py-1.5 font-mono text-xs break-all">{value}</code>
        <Button
          type="button"
          variant="outline"
          size="icon"
          className="size-8"
          aria-label={`${t('common.copy')}: ${label}`}
          onClick={() => void navigator.clipboard?.writeText(value).then(() => toast(t('common.copied')))}
        >
          <Copy aria-hidden="true" />
        </Button>
      </div>
    </div>
  )
}
