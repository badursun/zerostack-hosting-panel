import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { settingsApi } from '@/api/hooks'
import type { HoldingContact, HoldingPage, PublicPagesSettings } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { blankHoldingContact, blankHoldingPage } from '@/lib/holding'
import { HoldingPageFields, HoldingPreview } from '@/sheets/HoldingPageFields'
import { ErrorAlert, Field } from '@/ui/form'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'

/** The installation default holding page and the single "Contact details for customers"
 * setting used by the contact template and by notices to site owners. */
export function HoldingSettings() {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const query = useQuery({ queryKey: ['settings'], queryFn: settingsApi.get })
  const [pageDraft, setPageDraft] = useState<HoldingPage | null>(null)
  const [contactDraft, setContactDraft] = useState<HoldingContact | null>(null)
  const page = pageDraft ?? query.data?.holding_page ?? blankHoldingPage()
  const contact = contactDraft ?? query.data?.contact_details ?? blankHoldingContact()
  const savePage = useMutation({
    mutationFn: () => settingsApi.update({ holding_page: page }),
    onSuccess: (r: PublicPagesSettings) => {
      qc.setQueryData(['settings'], r)
      setPageDraft(r.holding_page)
      toast(t('settings.holding.saved'))
    },
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  const saveContact = useMutation({
    mutationFn: () => settingsApi.update({ contact_details: contact }),
    onSuccess: (r: PublicPagesSettings) => {
      qc.setQueryData(['settings'], r)
      setContactDraft(r.contact_details)
      toast(t('settings.contact.saved'))
    },
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  const setPage = (next: HoldingPage) => setPageDraft(next)
  const setContact = (next: HoldingContact) => setContactDraft(next)
  return (
    <>
      <SettingsCard title={t('settings.holdingPage')} description={t('settings.holdingPage.hint')}>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            savePage.mutate()
          }}
        >
          <ErrorAlert message={query.isError ? errorMessage(t, query.error) : ''} />
          <HoldingPageFields page={page} onChange={setPage} disabled={!query.isSuccess || savePage.isPending} idPrefix="default-holding" />
          <HoldingPreview page={page} contact={contact} state="maintenance" />
          <Button type="submit" className="w-fit max-sm:w-full" disabled={!query.isSuccess || savePage.isPending}>
            {t('settings.holding.save')}
          </Button>
        </form>
      </SettingsCard>
      <SettingsCard title={t('settings.contactDetails')} description={t('settings.contactDetails.hint')}>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            saveContact.mutate()
          }}
        >
          <ErrorAlert message={query.isError ? errorMessage(t, query.error) : ''} />
          <div className="grid gap-3 sm:grid-cols-2">
            <Field
              id="contact-name"
              label={t('settings.contact.name')}
              autoComplete="organization"
              maxLength={120}
              value={contact.name}
              onChange={(e) => setContact({ ...contact, name: e.target.value })}
              disabled={!query.isSuccess || saveContact.isPending}
            />
            <Field
              id="contact-phone"
              type="tel"
              label={t('settings.contact.phone')}
              autoComplete="tel"
              maxLength={60}
              value={contact.phone}
              onChange={(e) => setContact({ ...contact, phone: e.target.value })}
              disabled={!query.isSuccess || saveContact.isPending}
            />
            <Field
              id="contact-email"
              type="email"
              label={t('settings.contact.email')}
              autoComplete="email"
              value={contact.email}
              onChange={(e) => setContact({ ...contact, email: e.target.value })}
              disabled={!query.isSuccess || saveContact.isPending}
            />
            <Field
              id="contact-website"
              type="text"
              inputMode="url"
              label={t('settings.contact.website')}
              hint={t('settings.contact.websiteHint')}
              value={contact.website}
              onChange={(e) => setContact({ ...contact, website: e.target.value })}
              disabled={!query.isSuccess || saveContact.isPending}
            />
          </div>
          <Button type="submit" variant="outline" className="w-fit max-sm:w-full" disabled={!query.isSuccess || saveContact.isPending}>
            {t('settings.contact.save')}
          </Button>
        </form>
      </SettingsCard>
    </>
  )
}
