import { useRef, useState } from 'react'
import { X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { holdingApi } from '@/api/hooks'
import type { HoldingContact, HoldingPage } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { useDebounced } from '@/lib/debounce'
import { formatBytes } from '@/lib/format'
import { holdingPreviewURL, type HoldingMode } from '@/lib/holding'
import { cn } from '@/lib/utils'
import { Field } from '@/ui/form'
import { useToast } from '@/ui/toast'

const templates = [
  { value: 'plain', key: 'holding.template.plain' },
  { value: 'logo', key: 'holding.template.logo' },
  { value: 'contact', key: 'holding.template.contact' },
] as const

/** The fields shared by the installation default page and a site's own page. Text stays plain
 * text: the renderer escapes it, so no HTML editor is needed. */
export function HoldingPageFields({
  page,
  onChange,
  disabled = false,
  idPrefix,
}: {
  page: HoldingPage
  onChange: (page: HoldingPage) => void
  disabled?: boolean
  idPrefix: string
}) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const fileRef = useRef<HTMLInputElement>(null)
  const [uploading, setUploading] = useState(false)

  async function chooseLogo(file: File | undefined) {
    if (!file) return
    if (file.size > 200 * 1024) {
      toast(t('errors.holding.logo_too_large'), 'error')
      if (fileRef.current) fileRef.current.value = ''
      return
    }
    setUploading(true)
    try {
      const r = await holdingApi.uploadLogo(file)
      onChange({ ...page, logo: r.logo })
      toast(t('holding.logoAdded'))
    } catch (e) {
      toast(errorMessage(t, e), 'error')
    } finally {
      setUploading(false)
      if (fileRef.current) fileRef.current.value = ''
    }
  }

  return (
    <div className="grid gap-4">
      <fieldset className="grid gap-1.5">
        <legend className="text-sm font-medium">{t('holding.template')}</legend>
        <div className="grid gap-2 sm:grid-cols-3">
          {templates.map((item) => (
            <label
              key={item.value}
              className={cn(
                'pointer-coarse:min-h-11 flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 text-sm transition-colors',
                page.template === item.value ? 'border-primary bg-primary/5 font-medium' : 'hover:bg-muted/50',
                disabled && 'cursor-not-allowed opacity-60',
              )}
            >
              <input
                type="radio"
                name={`${idPrefix}-template`}
                value={item.value}
                className="accent-primary size-4 shrink-0"
                checked={page.template === item.value}
                onChange={() => onChange({ ...page, template: item.value })}
                disabled={disabled}
              />
              {t(item.key)}
            </label>
          ))}
        </div>
      </fieldset>
      <Field
        id={`${idPrefix}-title`}
        label={t('holding.title')}
        hint={t('holding.titleHint')}
        maxLength={200}
        value={page.title}
        onChange={(e) => onChange({ ...page, title: e.target.value })}
        disabled={disabled}
      />
      <div className="grid gap-1.5">
        <Label htmlFor={`${idPrefix}-text`}>{t('holding.text')}</Label>
        <Textarea
          id={`${idPrefix}-text`}
          aria-describedby={`${idPrefix}-text-hint`}
          rows={3}
          value={page.text}
          onChange={(e) => onChange({ ...page, text: e.target.value })}
          disabled={disabled}
        />
        <p id={`${idPrefix}-text-hint`} className="text-muted-foreground text-xs">
          {t('holding.textHint')}
        </p>
      </div>
      {page.template === 'logo' && (
        <div className="grid gap-1.5">
          <Label htmlFor={`${idPrefix}-logo`}>{t('holding.logo')}</Label>
          <p className="text-muted-foreground text-xs">{t('holding.logoHint')}</p>
          <input
            ref={fileRef}
            id={`${idPrefix}-logo`}
            type="file"
            accept="image/png,image/jpeg,image/webp"
            disabled={disabled || uploading}
            onChange={(e) => void chooseLogo(e.target.files?.[0])}
            className="file:bg-muted file:text-foreground text-muted-foreground block w-full cursor-pointer text-sm file:me-3 file:cursor-pointer file:rounded-md file:border-0 file:px-3 file:py-1.5 file:text-sm file:font-medium"
          />
          {uploading && <p className="text-muted-foreground text-xs">{t('holding.logoUploading')}</p>}
          {page.logo ? (
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span className="text-muted-foreground">{t('holding.logoAddedSize', { size: formatBytes(lang, page.logo.size) })}</span>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                disabled={disabled || uploading}
                onClick={() => onChange({ ...page, logo: undefined })}
              >
                <X aria-hidden="true" />
                {t('holding.logoRemove')}
              </Button>
            </div>
          ) : (
            !uploading && <p className="text-muted-foreground text-xs">{t('holding.logoNone')}</p>
          )}
          <span className="sr-only" aria-live="polite">
            {uploading ? t('holding.logoUploading') : ''}
          </span>
        </div>
      )}
    </div>
  )
}

/** The page as a visitor will see it, rendered by the control plane and shown in an iframe of
 * the panel's own origin. Changes are debounced so typing does not fetch for every letter. */
export function HoldingPreview({
  page,
  contact,
  state,
  title,
}: {
  page: HoldingPage
  contact: HoldingContact
  state: HoldingMode
  title?: string
}) {
  const { t } = useI18n()
  const raw = JSON.stringify({ state, page, contact_details: contact })
  const debounced = useDebounced(raw, 200)
  let parsed = { state, page, contact_details: contact } as { state: HoldingMode; page: HoldingPage; contact_details: HoldingContact }
  try {
    parsed = JSON.parse(debounced) as typeof parsed
  } catch {
    /* keep the current value */
  }
  const url = holdingPreviewURL(parsed)
  return (
    <div className="grid gap-1.5">
      <p className="text-sm font-medium">{title ?? t('holding.preview')}</p>
      <iframe
        key={url}
        src={url}
        title={t('holding.previewFrame')}
        sandbox=""
        className="bg-background h-80 w-full rounded-lg border"
      />
    </div>
  )
}
