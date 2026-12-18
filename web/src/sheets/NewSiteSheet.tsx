import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { api, ApiError } from '@/api/client'
import { keys, useGitAccounts, useSites, type CreateResult } from '@/api/hooks'
import { uploadForm } from '@/api/upload'
import { domainSuggestion, errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { bareDomain } from '@/lib/domain'
import { addYearISO, todayISO } from '@/lib/format'
import { DatePicker } from '@/ui/date-picker'
import { DomainInput, domainProblem } from '@/ui/domain-input'
import { ErrorAlert, Field } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { Steps } from '@/ui/steps'
import { DomainSetup } from './DomainSetup'
import { RepoPicker, type RepoChoice } from './RepoPicker'
import { Progress, ReportView, SourcePicker, type SourceKind } from './upload'

// Name → Domain → Expiry → ZIP → Create. The opening date is today unless changed.
export function NewSiteSheet({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && onClose()} title={t('new.title')} size="md" stackId="new">
      {open && <NewSiteForm onClose={onClose} />}
    </StackableSheet>
  )
}

function NewSiteForm({ onClose }: { onClose: () => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const { open } = useSheetNav()
  const [name, setName] = useState('')
  const [domain, setDomain] = useState('')
  const [checked, setChecked] = useState(false)
  const sites = useSites()
  const problem = domainProblem(t, bareDomain(domain), sites.data ?? [])
  const [expires, setExpires] = useState(addYearISO(todayISO()))
  const [opens, setOpens] = useState(todayISO())
  const [changeOpens, setChangeOpens] = useState(false)
  const [file, setFile] = useState<File | null>(null)
  const [kind, setKind] = useState<SourceKind>('zip')
  const [url, setUrl] = useState('')
  const accounts = useGitAccounts()
  const [picked, setPicked] = useState<RepoChoice | null>(null)
  const repo = picked ?? { account_id: accounts.data?.[0]?.id ?? '', repo: '', branch: 'main', subdir: '' }
  const ready = kind === 'zip' ? !!file : kind === 'url' ? !!url.trim() : !!repo.repo.trim()
  const [progress, setProgress] = useState<number | null | undefined>(undefined)
  const [error, setError] = useState<unknown>(null)
  const [result, setResult] = useState<CreateResult | null>(null)
  const busy = progress !== undefined
  const domainErr = error instanceof ApiError && error.code.startsWith('domain.') ? errorMessage(t, error) : ''
  const suggestion = domainSuggestion(error)

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setChecked(true)
    if (problem) return
    const address = bareDomain(domain)
    if (kind !== 'zip') {
      setError(null)
      setProgress(null)
      const site = { name, domain: address, expires_on: expires, opens_on: changeOpens ? opens : '' }
      try {
        const r =
          kind === 'url'
            ? await api<CreateResult>('POST', '/api/sites/from-url', { ...site, url: url.trim() })
            : await api<CreateResult>('POST', '/api/sites/from-git', { ...site, source: repo })
        setResult(r)
        await qc.invalidateQueries({ queryKey: keys.sites })
      } catch (err) {
        setError(err)
      } finally {
        setProgress(undefined)
      }
      return
    }
    if (!file) return
    setError(null)
    setProgress(0)
    const form = new FormData()
    form.set('name', name)
    form.set('domain', address)
    form.set('expires_on', expires)
    if (changeOpens) form.set('opens_on', opens)
    form.set('file', file)
    try {
      const r = await uploadForm<CreateResult>('/api/sites', form, (f) => setProgress(f < 1 ? f : null))
      setResult(r)
      await qc.invalidateQueries({ queryKey: keys.sites })
    } catch (err) {
      setError(err)
    } finally {
      setProgress(undefined)
    }
  }

  if (result) {
    return (
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
        <Steps step={2} labels={[t('new.step.site'), t('new.step.dns')]} />
        <p className="font-medium">{t('new.created', { name: result.site.name })}</p>
        <ReportView report={result.report} />
        <DomainSetup site={result.site} />
        <p className="text-muted-foreground text-xs">{t('new.later')}</p>
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>
            {t('common.done')}
          </Button>
          <Button onClick={() => open({ new: '', site: result.site.id }, true)}>{t('new.openSite')}</Button>
        </div>
      </div>
    )
  }

  return (
    <form className="grid gap-5" onSubmit={(e) => void submit(e)}>
      <Steps step={1} labels={[t('new.step.site'), t('new.step.dns')]} />
      <ErrorAlert message={error && !domainErr ? errorMessage(t, error) : ''} />
      <Field id="site-name" label={t('new.name')} required maxLength={200} value={name} onChange={(e) => setName(e.target.value)} disabled={busy} />
      <div className="grid gap-1.5">
        <DomainInput
          id="site-domain"
          label={t('new.domain')}
          hint={t('new.domainHint')}
          error={domainErr || (checked ? problem : '')}
          value={domain}
          disabled={busy}
          onChange={(next) => {
            if (next === domain) return
            setDomain(next)
            setChecked(false)
            if (domainErr) setError(null)
          }}
          onSettled={() => setChecked(true)}
        />
        {suggestion && (
          <Button type="button" variant="link" className="h-auto w-fit max-w-full justify-start p-0 text-start break-all whitespace-normal" onClick={() => setDomain(suggestion)}>
            {t('new.useSuggestion', { domain: suggestion })}
          </Button>
        )}
      </div>
      <div className="grid gap-1.5">
        <Label htmlFor="site-expires">{t('new.expires')}</Label>
        <DatePicker id="site-expires" value={expires} onChange={setExpires} required disabled={busy} />
      </div>
      {changeOpens ? (
        <div className="grid gap-1.5">
          <Label htmlFor="site-opens">{t('sites.col.opens')}</Label>
          <DatePicker id="site-opens" value={opens} onChange={setOpens} required disabled={busy} />
        </div>
      ) : (
        <p className="text-muted-foreground text-sm">
          {t('new.opensToday')}{' '}
          <Button type="button" variant="link" className="h-auto p-0 pointer-coarse:px-1 pointer-coarse:-mx-1" onClick={() => setChangeOpens(true)}>
            {t('new.changeOpens')}
          </Button>
        </p>
      )}
      <div className="grid gap-1.5">
        <span className="text-sm font-medium">{t('new.zip')}</span>
        <SourcePicker id="site-zip" kind={kind} onKind={setKind} file={file} onFile={setFile} url={url} onUrl={setUrl} disabled={busy} git={<RepoPicker value={repo} onChange={setPicked} />} />
        <p className="text-muted-foreground text-xs">{t('new.zipHint')}</p>
      </div>
      {busy && <Progress value={progress ?? null} label={kind !== 'zip' ? t('upload.downloading') : progress === null ? t('upload.publishing') : t('upload.uploading')} />}
      <div className="flex flex-wrap justify-end gap-2">
        <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" disabled={busy || !ready}>
          {t('new.create')}
        </Button>
      </div>
    </form>
  )
}
