import { StackableSheet } from '@/components/sheets'
import { useI18n } from '@/i18n/provider'
import { Markdown } from '@/ui/markdown'

/** The full release notes of an update, scrolling in their own sheet. */
export function ReleaseNotesSheet({ open, onClose, version, notes }: { open: boolean; onClose: () => void; version: string; notes: string }) {
  const { t } = useI18n()
  return (
    <StackableSheet open={open} onOpenChange={(next) => !next && onClose()} title={t('update.notes.title', { version })} size="lg">
      <Markdown source={notes} />
    </StackableSheet>
  )
}
