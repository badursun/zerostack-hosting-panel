import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { api, ApiError } from '@/api/client'
import { cloudflareApi, keys, useCloudflareAccounts, useGitAccounts, useSites, useSystem, type CreateResult } from '@/api/hooks'
import { uploadForm } from '@/api/upload'
import { domainSuggestion, errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { bareDomain } from '@/lib/domain'
import { isEmail } from '@/lib/email'
import { addYearISO, todayISO } from '@/lib/format'
import { DatePicker } from '@/ui/date-picker'
import { DomainInput, domainProblem } from '@/ui/domain-input'
import { ErrorAlert, Field } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { DomainSetup } from './DomainSetup'
import { NewSiteDns, type DnsApproval } from './NewSiteDns'
import { RepoPicker, type RepoChoice } from './RepoPicker'
import { invalidateSites } from './common'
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
  const [ownerEmail, setOwnerEmail] = useState('')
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
  const ownerErr = ownerEmail.trim() !== '' && !isEmail(ownerEmail.trim()) ? t('errors.site.invalid_owner_email') : ''
  const suggestion = domainSuggestion(error)

  const address = bareDomain(domain)
  const system = useSystem()
  const cloudflare = useCloudflareAccounts()
  const zones = useQuery({ queryKey: keys.cloudflareZones, queryFn: cloudflareApi.zones, enabled: !!cloudflare.data?.length })
  const inAccount = !problem && !!zones.data?.names.some((z) => address === z || address.endsWith(`.${z}`))
  const hasAddress = !!system.data?.public_ips.length
  const [updateDns, setUpdateDns] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const [updatingDns, setUpdatingDns] = useState(false)
  const [dns, setDns] = useState<{ error?: unknown } | null>(null)

  function submit(e: React.FormEvent) {
    e.preventDefault()
    setChecked(true)
    if (problem || !ready || ownerErr) return
    if (inAccount && hasAddress && updateDns) setConfirming(true)
    else void create(null)
  }

  async function create(approval: DnsApproval | null) {
    setConfirming(false)
    setError(null)
    setDns(null)
    setProgress(kind === 'zip' ? 0 : null)
    const site = { name, domain: address, expires_on: expires, opens_on: changeOpens ? opens : '', owner_email: ownerEmail.trim() }
    try {
      let r: CreateResult
      if (kind === 'zip' && file) {
        const form = new FormData()
        for (const [key, value] of Object.entries(site)) if (value) form.set(key, value)
        form.set('file', file)
        r = await uploadForm<CreateResult>('/api/sites', form, (f) => setProgress(f < 1 ? f : null))
      } else if (kind === 'url') r = await api<CreateResult>('POST', '/api/sites/from-url', { ...site, url: url.trim() })
      else r = await api<CreateResult>('POST', '/api/sites/from-git', { ...site, source: repo })
      // DNS last: a domain must not point here before its site does.
      const stored = r.site.domains.find((d) => d.primary)?.name
      if (approval && stored) {
        setUpdatingDns(true)
        setProgress(null)
        try {
          await cloudflareApi.dnsApply(r.site.id, { domain: stored, ...approval })
          setDns({})
        } catch (err) {
          setDns({ error: err })
        }
      }
      setResult(r)
      await invalidateSites(qc)
      void qc.invalidateQueries({ queryKey: ['cloudflare'] })
    } catch (err) {
      setError(err)
    } finally {
      setProgress(undefined)
      setUpdatingDns(false)
    }
  }

  if (result) {
    return (
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
        <Steps step={2} labels={[t('new.step.site'), t('new.step.dns')]} />
        <p className="font-medium">{t('new.created', { name: result.site.name })}</p>
        <ReportView report={result.report} />
        {dns && !dns.error && (
          <p role="status" className="text-sm font-medium text-[var(--status-ok-fg)]">
            {t('new.dnsUpdated')}
          </p>
        )}
        {!!dns?.error && <ErrorAlert message={t('new.dnsFailed', { error: cloudflareErrorText(t, dns.error) })} />}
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
    <form className="grid gap-5" onSubmit={submit}>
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
      <Field
        id="site-owner-email"
        type="email"
        autoComplete="email"
        label={t('new.ownerEmail')}
        hint={t('new.ownerEmailHint')}
        error={ownerErr}
        value={ownerEmail}
        onChange={(e) => setOwnerEmail(e.target.value)}
        disabled={busy}
      />
      {inAccount && (
        <Notice kind={hasAddress ? 'info' : 'bad'}>
          <label className="pointer-coarse:min-h-11 flex cursor-pointer items-start gap-3 font-medium">
            <input type="checkbox" className="accent-primary size-5 shrink-0" disabled={busy || !hasAddress} checked={hasAddress && updateDns} onChange={(e) => setUpdateDns(e.target.checked)} />
            {t('new.updateDns')}
          </label>
          <p className="text-xs">{t(hasAddress ? 'new.updateDnsHint' : 'domains.dnsNoIp')}</p>
        </Notice>
      )}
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
      {busy && <Progress value={progress ?? null} label={updatingDns ? t('cloudflare.dns.applying') : kind !== 'zip' ? t('upload.downloading') : progress === null ? t('upload.publishing') : t('upload.uploading')} />}
      <div className="flex flex-wrap justify-end gap-2">
        <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" disabled={busy || !ready}>
          {t('new.create')}
        </Button>
      </div>
      {/* Keyed by the domain: its answers never belong to another one. */}
      <NewSiteDns key={address} domain={address} open={confirming} onCancel={() => setConfirming(false)} onContinue={(approval) => void create(approval)} />
    </form>
  )
}
