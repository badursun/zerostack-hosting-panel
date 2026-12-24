import { Code } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { useI18n } from '@/i18n/provider'
import { contactFormSnippet } from '@/lib/form-snippet'
import { Copyable } from '@/ui/copyable'
import { GuideLink } from '@/ui/guide-link'
import { Notice } from '@/ui/notice'
import { ToolCell } from '@/ui/tool-grid'

/** The manual way to add a form. Brought forward when the pages have no usable form; a tool otherwise. */
export function ManualFormsRow({ prominent, onClick }: { prominent: boolean; onClick: () => void }) {
  const { t } = useI18n()
  if (!prominent) return <ToolCell icon={Code} title={t('forms.manual.title')} hint={t('forms.manual.hint')} onClick={onClick} />
  return (
    <Notice>
      <p>{t('forms.manual.prominentDesc')}</p>
      <Button type="button" variant="outline" size="sm" className="w-fit" onClick={onClick}>
        <Code aria-hidden="true" />
        {t('forms.manual.title')}
      </Button>
    </Notice>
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
