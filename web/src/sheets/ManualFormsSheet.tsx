import { ChevronRight, Code } from 'lucide-react'
import { StackableSheet } from '@/components/sheets'
import { useI18n } from '@/i18n/provider'
import { contactFormSnippet } from '@/lib/form-snippet'
import { Copyable } from '@/ui/copyable'
import { GuideLink } from '@/ui/guide-link'

/** The manual way to add a form. Prominent when the pages have no usable form; a quiet row otherwise. */
export function ManualFormsRow({ prominent, onClick }: { prominent: boolean; onClick: () => void }) {
  const { t } = useI18n()
  if (!prominent) {
    return (
      <button
        type="button"
        onClick={onClick}
        className="group hover:bg-accent/60 focus-visible:ring-ring/50 flex w-full items-center gap-3 px-4 py-2 text-start text-sm outline-none focus-visible:ring-[3px]"
      >
        <Code aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
        <span className="min-w-0 flex-1">{t('forms.manual.title')}</span>
        <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 shrink-0 transition-transform group-hover:translate-x-0.5" />
      </button>
    )
  }
  return (
    <button
      type="button"
      onClick={onClick}
      className="group border-primary bg-primary/5 hover:bg-primary/10 focus-visible:ring-ring/50 flex w-full items-center gap-4 border p-4 text-start outline-none focus-visible:ring-[3px]"
    >
      <span className="bg-primary/10 text-primary flex size-12 shrink-0 items-center justify-center">
        <Code aria-hidden="true" className="size-6" />
      </span>
      <span className="grid min-w-0 flex-1 gap-0.5">
        <span className="text-sm font-medium">{t('forms.manual.title')}</span>
        <span className="text-muted-foreground text-xs">{t('forms.manual.prominentDesc')}</span>
      </span>
      <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 shrink-0 transition-transform group-hover:translate-x-0.5" />
    </button>
  )
}

/** The short code to copy into a page and the few steps around it. */
export function ManualFormsSheet({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t, lang } = useI18n()
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && onClose()} title={t('forms.manual.title')} size="md">
      <ol className="grid min-w-0 list-decimal grid-cols-[minmax(0,1fr)] gap-4 ps-5 text-sm">
        <li className="min-w-0">
          <div className="grid min-w-0 gap-3">
            <span>{t('forms.manual.step1')}</span>
            <Copyable label={t('forms.manual.codeLabel')} value={contactFormSnippet(lang)} block />
          </div>
        </li>
        <li className="min-w-0">{t('forms.manual.step2')}</li>
        <li className="min-w-0">{t('forms.manual.step3')}</li>
      </ol>
      <GuideLink guide="contact-form" />
    </StackableSheet>
  )
}
