import { useCallback, useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { api, ApiError } from '@/api/client'
import { cloudflareApi, keys, useCloudflareAccounts, useDomainTwin, useGitAccounts, useSites, useSystem, type CreateResult } from '@/api/hooks'
import { newUploadProgressId, uploadForm, waitUploadSettled } from '@/api/upload'
import { domainSuggestion, errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { bareDomain } from '@/lib/domain'
import { isEmail } from '@/lib/email'
import { addYearISO, todayISO } from '@/lib/format'
import { DatePicker } from '@/ui/date-picker'
import { DomainInput, domainProblem } from '@/ui/domain-input'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert, Field } from '@/ui/form'
import { useSheetNav } from '@/ui/nav'
import { Notice } from '@/ui/notice'
import { Steps } from '@/ui/steps'
import { useToast } from '@/ui/toast'
import { BulkImport } from './BulkImport'
import { AlsoWww } from './DomainsSheet'
import { DomainSetup } from './DomainSetup'
import { NewSiteDns, type DnsApproval } from './NewSiteDns'
import { RepoPicker, type RepoChoice } from './RepoPicker'
import { invalidateSites } from './common'
import { Progress, ReportView, SourcePicker, type SourceKind, type UploadProgressState, uploadProgressView } from './upload'

type CloseOutcome = { created: boolean; name: string }
type CloseGuard = { current: { busy: boolean; kind: SourceKind; abort: () => Promise<CloseOutcome> } }
type CreatedSite = { name: string; domains: { name: string; display?: string }[] }
type CancelledOutcome = { createdName: string } | 'not_created'

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))

async function findCreatedSite(address: string, name: string): Promise<string | null> {
  const data = await api<{ sites: CreatedSite[] }>('GET', '/api/sites')
  const wantedDomain = address.trim().toLowerCase()
  const wantedName = name.trim()
  const found = (data.sites ?? []).find(
    (s) =>
      s.name.trim() === wantedName &&
      s.domains.some((d) => d.name.toLowerCase() === wantedDomain || (d.display ?? '').toLowerCase() === wantedDomain),
  )
  return found ? found.name : null
}

/** After a cancelled create timed out, keeps checking until the server settles and reports it. */
async function recheckCancelledCreate(
  progressId: string,
  address: string,
  name: string,
  report: (outcome: CancelledOutcome) => Promise<void> | void,
): Promise<void> {
  for (let attempt = 0; attempt < 4; attempt++) {
    const settled = await waitUploadSettled(progressId, { timeoutMs: 15_000, intervalMs: 500 })
    if (!settled) {
      await sleep(2_000)
      continue
    }
    try {
      const createdName = await findCreatedSite(address, name)
      await report(createdName ? { createdName } : 'not_created')
      return
    } catch {
      await sleep(2_000)
    }
  }
}

// Name → Domain → Expiry → ZIP → Create. The opening date is today unless changed.
export function NewSiteSheet({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const [confirmClose, setConfirmClose] = useState(false)
  const [closeKind, setCloseKind] = useState<SourceKind>('zip')
  const guard = useRef<{ busy: boolean; kind: SourceKind; abort: () => Promise<CloseOutcome> }>({
    busy: false,
    kind: 'zip',
    abort: async () => ({ created: false, name: '' }),
  })
  return (
    <>
      <StackableSheet
        open={open}
        onOpenChange={(o) => {
          if (o) return
          if (guard.current.busy) {
            setCloseKind(guard.current.kind)
            setConfirmClose(true)
          } else onClose()
        }}
        title={t('new.title')}
        size="md"
        stackId="new"
      >
        {open && <NewSiteForm onClose={onClose} guardRef={guard} />}
      </StackableSheet>
      <ConfirmDialog
        open={confirmClose}
        onOpenChange={setConfirmClose}
        title={t(closeKind === 'zip' ? 'new.closeTitleUpload' : 'new.closeTitleDownload')}
        confirmLabel={t(closeKind === 'zip' ? 'new.cancelUpload' : 'new.cancelDownload')}
        cancelLabel={t(closeKind === 'zip' ? 'new.keepUploading' : 'new.keepDownloading')}
        destructive
        description={<p>{t(closeKind === 'zip' ? 'new.closeExplainUpload' : 'new.closeExplainDownload')}</p>}
        onConfirm={async () => {
          await guard.current.abort()
          onClose()
        }}
      />
    </>
  )
}

function NewSiteForm({ onClose, guardRef }: { onClose: () => void; guardRef: CloseGuard }) {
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
  const [progress, setProgress] = useState<UploadProgressState | undefined>(undefined)
  const progressView = uploadProgressView(t, progress)
  const [aborting, setAborting] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [result, setResult] = useState<CreateResult | null>(null)
  const busy = progress !== undefined || aborting
  const controllerRef = useRef<AbortController | null>(null)
  const progressIdRef = useRef('')
  const cancelledRef = useRef(false)
  const pendingRef = useRef<Promise<void> | null>(null)
  const toast = useToast()
  const domainErr = error instanceof ApiError && error.code.startsWith('domain.') ? errorMessage(t, error) : ''
  const ownerErr = ownerEmail.trim() !== '' && !isEmail(ownerEmail.trim()) ? t('errors.site.invalid_owner_email') : ''
  const suggestion = domainSuggestion(error)

  const address = bareDomain(domain)
  // An apex (or www.<apex>) also answers its twin, forwarding: on unless switched off. The lookup
  // only decides whether the switch shows; the wish is always sent, and the server adds the twin
  // only when there is a free one, so a quick Create never loses it.
  const twin = useDomainTwin(!problem && address ? address : '')
  const offerWww = !!twin.data?.twin_free
  const [alsoWww, setAlsoWww] = useState(true)
  const www = alsoWww
  const system = useSystem()
  const cloudflare = useCloudflareAccounts()
  const zones = useQuery({ queryKey: keys.cloudflareZones, queryFn: cloudflareApi.zones, enabled: !!cloudflare.data?.length })
  const inAccount = !problem && !!zones.data?.names.some((z) => address === z || address.endsWith(`.${z}`))
  const hasAddress = !!system.data?.public_ips.length
  const maxUpload = system.data?.max_upload ?? 0
  const fileTooLarge = kind === 'zip' && file && maxUpload > 0 && file.size > maxUpload
    ? new ApiError(413, 'upload.too_large', { max: maxUpload, size: file.size })
    : null
  const [updateDns, setUpdateDns] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const [updatingDns, setUpdatingDns] = useState(false)
  const [dns, setDns] = useState<{ error?: unknown } | null>(null)
  const [bulk, setBulk] = useState<File[] | null>(null)

  const abortCreate = useCallback(async (): Promise<CloseOutcome> => {
    cancelledRef.current = true
    setAborting(true)
    controllerRef.current?.abort()
    await pendingRef.current?.catch(() => undefined)
    const progressId = progressIdRef.current
    const recheckLater = () => {
      if (!progressId) return
      void recheckCancelledCreate(progressId, address, name, async (outcome) => {
        if (outcome === 'not_created') {
          toast(t('new.notCreated'))
          return
        }
        await invalidateSites(qc)
        toast(t('new.created', { name: outcome.createdName }))
      })
    }
    // The server ignores cancellation once the commit started. Wait until its handler has
    // finished with this progress entry before asking whether the site exists.
    if (progressId) {
      const settled = await waitUploadSettled(progressId)
      if (!settled) {
        toast(t('new.resultUnknown'))
        recheckLater()
        return { created: false, name }
      }
    }
    try {
      const foundName = await findCreatedSite(address, name)
      if (foundName) {
        await invalidateSites(qc)
        toast(t('new.created', { name: foundName }))
        return { created: true, name: foundName }
      }
    } catch {
      toast(t('new.resultUnknown'))
      recheckLater()
    }
    return { created: false, name }
  }, [address, name, qc, t, toast])
  useEffect(() => {
    guardRef.current = { busy, kind, abort: abortCreate }
  }, [guardRef, busy, kind, abortCreate])

  function submit(e: React.FormEvent) {
    e.preventDefault()
    setChecked(true)
    if (problem || !ready || ownerErr || fileTooLarge) return
    if (inAccount && hasAddress && updateDns) setConfirming(true)
    else void create(null)
  }

  async function create(approval: DnsApproval | null) {
    if (fileTooLarge) {
      setError(fileTooLarge)
      return
    }
    setConfirming(false)
    setError(null)
    setDns(null)
    cancelledRef.current = false
    setAborting(false)
    const progressId = newUploadProgressId()
    progressIdRef.current = progressId
    const controller = new AbortController()
    controllerRef.current = controller
    setProgress(kind === 'zip' ? 0 : null)
    const site = { name, domain: address, expires_on: expires, opens_on: changeOpens ? opens : '', owner_email: ownerEmail.trim(), www }
    const run = (async () => {
      try {
        let r: CreateResult
        if (kind === 'zip' && file) {
          const form = new FormData()
          for (const [key, value] of Object.entries(site)) if (value) form.set(key, value === true ? '1' : String(value))
          form.set('file', file)
          r = await uploadForm<CreateResult>('/api/sites', form, (f) => setProgress(f < 1 ? f : null), {
            signal: controller.signal,
            progressId,
            onServerProgress: (p) => setProgress(p.total > 0 ? { done: p.done, total: p.total } : null),
          })
        } else if (kind === 'url') {
          r = await api<CreateResult>('POST', '/api/sites/from-url', { ...site, url: url.trim() }, {
            signal: controller.signal,
            headers: { 'X-Progress-Id': progressId },
          })
        } else {
          r = await api<CreateResult>('POST', '/api/sites/from-git', { ...site, source: repo }, {
            signal: controller.signal,
            headers: { 'X-Progress-Id': progressId },
          })
        }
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
        if (cancelledRef.current || (err instanceof ApiError && err.code === 'request.cancelled')) return
        setError(err)
      } finally {
        if (controllerRef.current === controller) controllerRef.current = null
        setProgress(undefined)
        setUpdatingDns(false)
      }
    })()
    pendingRef.current = run
    await run
    if (pendingRef.current === run) pendingRef.current = null
  }

  if (bulk) return <BulkImport files={bulk} onClose={onClose} guardRef={guardRef} />

  if (result) {
    return (
      <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
        <Steps step={2} labels={[t('new.step.site'), t('new.step.dns')]} />
        <p className="font-medium">{t('new.created', { name: result.site.name })}</p>
        <ReportView report={result.report} />
        {!!dns?.error && <ErrorAlert message={t('new.dnsFailed', { error: cloudflareErrorText(t, dns.error) })} />}
        <DomainSetup site={result.site} dnsUpdated={!!dns && !dns.error} />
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
      <ErrorAlert message={fileTooLarge ? errorMessage(t, fileTooLarge) : error && !domainErr ? errorMessage(t, error) : ''} />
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
        {offerWww && twin.data && <AlsoWww domain={twin.data.twin_display} checked={alsoWww} disabled={busy} onChange={setAlsoWww} />}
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
        <SourcePicker id="site-zip" kind={kind} onKind={setKind} file={file} onFile={setFile} onFiles={setBulk} url={url} onUrl={setUrl} disabled={busy} git={<RepoPicker value={repo} onChange={setPicked} />} />
        <p className="text-muted-foreground text-xs">{t('new.zipHint')}</p>
        {kind === 'zip' && <p className="text-muted-foreground text-xs">{t('new.zipManyHint')}</p>}
      </div>
      {busy && (
        <Progress
          value={progressView.value}
          detail={progressView.detail}
          label={updatingDns ? t('cloudflare.dns.applying') : kind !== 'zip' ? t('upload.downloading') : typeof progress === 'number' ? t('upload.uploading') : t('upload.publishing')}
        />
      )}
      <div className="flex flex-wrap justify-end gap-2">
        <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" disabled={busy || !ready || !!fileTooLarge}>
          {t('new.create')}
        </Button>
      </div>
      {/* Keyed by the domain: its answers never belong to another one. */}
      <NewSiteDns key={address} domain={address} www={www} open={confirming} onCancel={() => setConfirming(false)} onContinue={(approval) => void create(approval)} />
    </form>
  )
}
