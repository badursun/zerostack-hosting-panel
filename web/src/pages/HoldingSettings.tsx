import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { settingsApi } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { HoldingContact, HoldingPage, PublicPagesSettings } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { blankHoldingContact, blankHoldingPage } from '@/lib/holding'
import { HoldingPageFields, HoldingPreview } from '@/sheets/HoldingPageFields'
import { ConflictNotice } from '@/ui/conflict'
import { ErrorAlert, Field } from '@/ui/form'
import { useToast } from '@/ui/toast'
import { SettingsCard } from './SettingsCard'

type Conflict = { kind: 'page' | 'contact'; current: PublicPagesSettings; changes: string[] }

/** The installation default holding page and the single "Contact details for customers"
 * setting used by the contact template and by notices to site owners. */
export function HoldingSettings() {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const query = useQuery({ queryKey: ['settings'], queryFn: settingsApi.get })
  const [pageDraft, setPageDraft] = useState<HoldingPage | null>(null)
  const [contactDraft, setContactDraft] = useState<HoldingContact | null>(null)
  const [conflict, setConflict] = useState<Conflict | null>(null)
  const page = pageDraft ?? query.data?.holding_page ?? blankHoldingPage()
  const contact = contactDraft ?? query.data?.contact_details ?? blankHoldingContact()
  const savePage = useMutation({
    mutationFn: (v: { body: { holding_page: HoldingPage }; version: string }) => settingsApi.update(v.body, v.version),
    onSuccess: (r: PublicPagesSettings) => {
      putQueryData(qc, ['settings'], r)
      setPageDraft(r.holding_page)
      setConflict(null)
      toast(t('settings.holding.saved'))
    },
    onError: (e, v) => {
      const cur = conflictCurrent<PublicPagesSettings>(e)
      if (cur) {
        setConflict({
          kind: 'page',
          current: cur,
          changes: objectChanges(t, v.body.holding_page, cur.holding_page, {
            template: t('holding.template'),
            title: t('holding.title'),
            text: t('holding.text'),
          }),
        })
        return
      }
      toast(errorMessage(t, e), 'error')
    },
  })
  const saveContact = useMutation({
    mutationFn: (v: { body: { contact_details: HoldingContact }; version: string }) => settingsApi.update(v.body, v.version),
    onSuccess: (r: PublicPagesSettings) => {
      putQueryData(qc, ['settings'], r)
      setContactDraft(r.contact_details)
      setConflict(null)
      toast(t('settings.contact.saved'))
    },
    onError: (e, v) => {
      const cur = conflictCurrent<PublicPagesSettings>(e)
      if (cur) {
        setConflict({
          kind: 'contact',
          current: cur,
          changes: objectChanges(t, v.body.contact_details, cur.contact_details, {
            name: t('settings.contact.name'),
            phone: t('settings.contact.phone'),
            email: t('settings.contact.email'),
            website: t('settings.contact.website'),
          }),
        })
        return
      }
      toast(errorMessage(t, e), 'error')
    },
  })
  const setPage = (next: HoldingPage) => setPageDraft(next)
  const setContact = (next: HoldingContact) => setContactDraft(next)
  const reload = () => {
    if (!conflict) return
    putQueryData(qc, ['settings'], conflict.current)
    if (conflict.kind === 'page') setPageDraft(conflict.current.holding_page)
    else setContactDraft(conflict.current.contact_details)
    savePage.reset()
    saveContact.reset()
    setConflict(null)
  }
  const applyMine = () => {
    if (!conflict) return
    const version = conflict.current.version ?? ''
    if (conflict.kind === 'page') savePage.mutate({ body: { holding_page: page }, version })
    else saveContact.mutate({ body: { contact_details: contact }, version })
  }
  return (
    <>
      <SettingsCard title={t('settings.holdingPage')} description={t('settings.holdingPage.hint')}>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            setConflict(null)
            savePage.mutate({ body: { holding_page: page }, version: query.data?.version ?? '' })
          }}
        >
          <ErrorAlert message={query.isError ? errorMessage(t, query.error) : ''} />
          {conflict?.kind === 'page' && (
            <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={savePage.isPending} />
          )}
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
            setConflict(null)
            saveContact.mutate({ body: { contact_details: contact }, version: query.data?.version ?? '' })
          }}
        >
          <ErrorAlert message={query.isError ? errorMessage(t, query.error) : ''} />
          {conflict?.kind === 'contact' && (
            <ConflictNotice changes={conflict.changes} onReload={reload} onApplyMine={applyMine} busy={saveContact.isPending} />
          )}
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
