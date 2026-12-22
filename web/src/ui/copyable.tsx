import { Copy } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/i18n/provider'
import { useToast } from './toast'

/** A value to paste elsewhere, with a copy button. Block keeps the lines of a code snippet. */
export function Copyable({ label, value, block = false }: { label: string; value: string; block?: boolean }) {
  const { t } = useI18n()
  const toast = useToast()
  return (
    <div className="grid min-w-0 gap-1">
      <span className="text-muted-foreground min-w-0 text-xs">{label}</span>
      <div className="flex min-w-0 items-start gap-2">
        {block ? (
          <pre className="bg-muted min-w-0 flex-1 rounded-md px-2 py-1.5 font-mono text-xs leading-5 whitespace-pre-wrap [overflow-wrap:anywhere]">{value}</pre>
        ) : (
          <code className="bg-muted min-w-0 flex-1 rounded-md px-2 py-1.5 font-mono text-xs break-all">{value}</code>
        )}
        <Button
          type="button"
          variant="outline"
          size="icon"
          className="size-8 shrink-0"
          aria-label={`${t('common.copy')}: ${label}`}
          onClick={() => void navigator.clipboard?.writeText(value).then(() => toast(t('common.copied')))}
        >
          <Copy aria-hidden="true" />
        </Button>
      </div>
    </div>
  )
}
