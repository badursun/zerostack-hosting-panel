import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { Plus, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { StackableSheet } from '@/components/sheets'
import { siteApi } from '@/api/hooks'
import type { Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { ErrorAlert, Field, Section } from '@/ui/form'
import { useToast } from '@/ui/toast'
import { useRefreshSite } from './common'

type DomainRow = { name: string; primary: boolean; redirect: boolean }

export function DetailsSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && onClose()} title={t('site.details')} size="md">
      {/* Remount on open so the form starts from the saved values. */}
      {open && <DetailsForm key={site.updated_at} site={site} onClose={onClose} t={t} />}
    </StackableSheet>
  )
}

function DetailsForm({ site, onClose, t }: { site: Site; onClose: () => void; t: ReturnType<typeof useI18n>['t'] }) {
  const toast = useToast()
  const refresh = useRefreshSite(site.id)
  const [name, setName] = useState(site.name)
  const [opens, setOpens] = useState(site.opens_on)
  const [expires, setExpires] = useState(site.expires_on)
  const [domains, setDomains] = useState<DomainRow[]>(site.domains.map((d) => ({ name: d.display, primary: d.primary, redirect: d.redirect })))
  const save = useMutation({
    mutationFn: () => siteApi.update(site.id, { name, opens_on: opens, expires_on: expires, domains }),
    onSuccess: async () => {
      await refresh()
      toast(t('common.saved'))
      onClose()
    },
  })
  const update = (i: number, patch: Partial<DomainRow>) =>
    setDomains((list) =>
      list.map((d, j) => (j === i ? { ...d, ...patch } : patch.primary ? { ...d, primary: false } : d)),
    )
  return (
    <form
      className="grid gap-6"
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate()
      }}
    >
      <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
      <Field id="name" label={t('new.name')} required value={name} onChange={(e) => setName(e.target.value)} />
      <div className="grid gap-3 sm:grid-cols-2">
        <Field id="opens" type="date" label={t('sites.col.opens')} required value={opens} onChange={(e) => setOpens(e.target.value)} />
        <Field id="expires" type="date" label={t('sites.col.expires')} required value={expires} onChange={(e) => setExpires(e.target.value)} />
      </div>
      <Section
        title={t('site.domains')}
        action={
          <Button type="button" variant="ghost" size="sm" onClick={() => setDomains((l) => [...l, { name: '', primary: false, redirect: true }])}>
            <Plus aria-hidden="true" />
            {t('details.addDomain')}
          </Button>
        }
      >
        <ul className="grid gap-3">
          {domains.map((d, i) => (
            <li key={i} className="grid gap-2 rounded-md border p-3">
              <div className="flex gap-2">
                <Input aria-label={t('new.domain')} required value={d.name} onChange={(e) => update(i, { name: e.target.value })} />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  disabled={d.primary}
                  aria-label={t('details.removeDomain', { domain: d.name })}
                  onClick={() => setDomains((l) => l.filter((_, j) => j !== i))}
                >
                  <X aria-hidden="true" />
                </Button>
              </div>
              <div className="flex flex-wrap gap-4 text-sm">
                <label className="flex items-center gap-2">
                  <input type="radio" name="primary" checked={d.primary} onChange={() => update(i, { primary: true, redirect: false })} />
                  {t('site.domain.primary')}
                </label>
                {!d.primary && (
                  <label className="flex items-center gap-2">
                    <input type="checkbox" checked={d.redirect} onChange={(e) => update(i, { redirect: e.target.checked })} />
                    {t('details.redirectToPrimary')}
                  </label>
                )}
              </div>
            </li>
          ))}
        </ul>
      </Section>
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" onClick={onClose}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" disabled={save.isPending}>
          {t('common.save')}
        </Button>
      </div>
    </form>
  )
}
