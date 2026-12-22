import { useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, Cloud, ExternalLink, Globe, Power, RefreshCw, ShieldCheck } from 'lucide-react'
import { Link } from 'react-router'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { formsApi, formsTurnstileApi, keys } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { FormsTurnstilePlan, Site, SiteForms, SiteFormsTurnstile } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText, codeText } from '@/lib/cloudflare'
import { conflictCurrent, objectChanges } from '@/lib/conflict'
import { BeforeAfter } from '@/ui/before-after'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { ErrorAlert, Field, SecretField } from '@/ui/form'
import { Notice } from '@/ui/notice'
import { useToast } from '@/ui/toast'
import { ToolRunning } from '@/ui/tool'

export const TURNSTILE_URL = 'https://dash.cloudflare.com/?to=/:account/turnstile'

/** The keys as the server takes them: the secret is only written, never read back. */
function editable(forms: SiteForms) {
  const { turnstile_secret_set: _, turnstile_secret: __, ...rest } = forms.settings
  return rest
}

function domainsText(t: ReturnType<typeof useI18n>['t'], list: string[]): string {
  return list.length > 0 ? list.join(', ') : t('forms.turnstile.plan.none')
}

const PROBLEMS = ['missing_secret', 'invalid_secret', 'unreachable', 'domains'] as const

function ProblemNotice({ problem }: { problem: string }) {
  const { t } = useI18n()
  if (!problem) return null
  const known = (PROBLEMS as readonly string[]).includes(problem)
  return (
    <Notice kind="bad">
      <p>{known ? t(`forms.turnstile.problem.${problem}` as 'forms.turnstile.problem.missing_secret') : problem}</p>
    </Notice>
  )
}

function FormsOffNotice({ onEnableForms }: { onEnableForms: () => void }) {
  const { t } = useI18n()
  return (
    <Notice kind="warn">
      <p>{t('forms.turnstile.formsOff')}</p>
      <Button type="button" variant="outline" size="sm" className="w-fit" onClick={onEnableForms}>
        <Power aria-hidden="true" />
        {t('forms.turnstile.formsOffAction')}
      </Button>
    </Notice>
  )
}

function WidgetValue({ name }: { name: string }) {
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      <ShieldCheck aria-hidden="true" className="text-muted-foreground size-3.5 shrink-0" />
      <span className="min-w-0 break-words">{name}</span>
    </span>
  )
}

function DomainValue({ domain }: { domain: string }) {
  return (
    <span className="flex min-w-0 items-start gap-1.5">
      <Globe aria-hidden="true" className="text-muted-foreground mt-0.5 size-3.5 shrink-0" />
      <span className="min-w-0 break-all">{domain}</span>
    </span>
  )
}

function planRows(plan: FormsTurnstilePlan) {
  const oldSet = new Set(plan.old_domains)
  const newSet = new Set(plan.new_domains)
  const rows: { key: string; from: React.ReactNode | null; to: React.ReactNode | null; same?: boolean }[] = plan.new_widget
    ? [{ key: 'widget', from: null, to: <WidgetValue name={plan.widget_name} /> }]
    : []
  for (const domain of plan.old_domains) {
    if (newSet.has(domain)) {
      rows.push({
        key: `same:${domain}`,
        from: <DomainValue domain={domain} />,
        to: <DomainValue domain={domain} />,
        same: true,
      })
    } else {
      rows.push({ key: `removed:${domain}`, from: <DomainValue domain={domain} />, to: null })
    }
  }
  for (const domain of plan.new_domains) {
    if (!oldSet.has(domain)) {
      rows.push({ key: `added:${domain}`, from: null, to: <DomainValue domain={domain} /> })
    }
  }
  return rows
}

function PlanCard({ plan, onApply, busy }: { plan: FormsTurnstilePlan; onApply: () => void; busy: boolean }) {
  const { t } = useI18n()
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-3 border p-4 text-sm" aria-label={t('forms.turnstile.plan.title')}>
      <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1.5">
        <span className="flex min-w-0 items-center gap-1.5">
          <Cloud aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
          <span className="min-w-0 font-medium break-all">{plan.account_label || plan.account_id}</span>
        </span>
        {!plan.new_widget && (
          <span className="flex min-w-0 items-center gap-1.5">
            <ShieldCheck aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
            <span className="min-w-0 break-words">{plan.widget_name}</span>
          </span>
        )}
      </div>
      <BeforeAfter label={t('forms.turnstile.plan.title')} before={t('change.now')} after={t('change.after')} rows={planRows(plan)} />
      <div>
        <Button type="button" disabled={busy} onClick={onApply}>
          <ShieldCheck aria-hidden="true" />
          {t('forms.turnstile.cloudflare.apply')}
        </Button>
      </div>
    </section>
  )
}

/** Holds the plan's place while Cloudflare is asked, so the content below stays put. */
function PlanLoading() {
  const { t } = useI18n()
  const rows = [0, 1].map((row) => ({
    key: `row-${row}`,
    from: <Skeleton className="h-5 w-28" />,
    to: <Skeleton className="h-5 w-32" />,
    same: true,
  }))
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-3 border p-4 text-sm" aria-label={t('forms.turnstile.plan.title')} aria-busy="true">
      <span role="status" className="sr-only">
        {t('forms.turnstile.cloudflare.checking')}
      </span>
      <div className="flex min-w-0 items-center gap-1.5">
        <Skeleton className="size-4 rounded-full" />
        <Skeleton className="h-4 w-36" />
      </div>
      <BeforeAfter label={t('forms.turnstile.plan.title')} before={t('change.now')} after={t('change.after')} rows={rows} />
      <Skeleton className="h-9 w-32" />
    </section>
  )
}

function appliedLabel(t: ReturnType<typeof useI18n>['t'], plan: FormsTurnstilePlan | null): string {
  if (plan?.new_widget) return t('forms.turnstile.cloudflare.applyingCreate')
  if (plan?.action === 'update_widget') return t('forms.turnstile.cloudflare.applyingUpdate')
  return t('forms.turnstile.cloudflare.applying')
}

type Applied = { widget: string; account: string; domains: string[] }

/** Turnstile setup: one click through a connected Cloudflare account, or two keys by hand. */
export function TurnstileSheet({
  site,
  forms,
  open,
  onClose,
  onEnableForms,
}: {
  site: Site
  forms: SiteForms
  open: boolean
  onClose: () => void
  onEnableForms: () => void
}) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const [wasOpen, setWasOpen] = useState(open)
  const [session, setSession] = useState(0)
  if (open !== wasOpen) {
    setWasOpen(open)
    if (open) setSession((n) => n + 1)
  }
  const query = useQuery({
    queryKey: [...keys.forms(site.id), 'turnstile'],
    queryFn: () => formsTurnstileApi.status(site.id),
    enabled: open,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  })
  const refresh = async () => {
    await Promise.all([
      qc.invalidateQueries({ queryKey: keys.forms(site.id) }),
      qc.invalidateQueries({ queryKey: keys.site(site.id) }),
      qc.invalidateQueries({ queryKey: keys.sites, exact: true }),
    ])
  }
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && onClose()} title={t('forms.turnstile.title')} subtitle={site.domains.find((d) => d.primary)?.display} size="lg" loading={open && query.isPending}>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
        {query.isFetching && !query.data && <ToolRunning title={t('forms.turnstile.plan.title')} />}
        {query.isError && !query.isFetching && (
          <div className="grid gap-3">
            <ErrorAlert message={errorMessage(t, query.error)} />
            <Button variant="outline" size="sm" className="w-fit" onClick={() => void query.refetch()}>
              {t('common.retry')}
            </Button>
          </div>
        )}
        {query.data && <TurnstileBody key={session} site={site} forms={forms} status={query.data} refresh={refresh} onClose={onClose} onEnableForms={onEnableForms} />}
      </div>
    </StackableSheet>
  )
}

function TurnstileBody({
  site,
  forms,
  status,
  refresh,
  onClose,
  onEnableForms,
}: {
  site: Site
  forms: SiteForms
  status: SiteFormsTurnstile
  refresh: () => Promise<void>
  onClose: () => void
  onEnableForms: () => void
}) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [siteKey, setSiteKey] = useState(status.site_key)
  const [secret, setSecret] = useState('')
  const [plan, setPlan] = useState<FormsTurnstilePlan | null>(null)
  const [previewError, setPreviewError] = useState<unknown>(null)
  const [applied, setApplied] = useState<Applied | null>(null)
  const [confirmApply, setConfirmApply] = useState(false)
  const [confirmOff, setConfirmOff] = useState(false)
  const [conflict, setConflict] = useState<{ current: SiteForms; action: 'save' | 'off'; changes: string[] } | null>(null)
  const previewLock = useRef(false)
  const onFormsConflict = (e: unknown, action: 'save' | 'off'): boolean => {
    const cur = conflictCurrent<SiteForms>(e)
    if (!cur) return false
    setConflict({
      current: cur,
      action,
      changes: objectChanges(
        t,
        { enabled: forms.enabled, ...forms.settings },
        { enabled: cur.enabled, ...cur.settings },
        { enabled: t('forms.receive.switch'), turnstile_site_key: t('forms.turnstile.rowTitle'), turnstile_secret_set: t('forms.turnstile.rowTitle') },
      ),
    })
    return true
  }
  const conflictReload = () => {
    if (!conflict) return
    putQueryData(qc, keys.forms(site.id), conflict.current)
    setSiteKey(conflict.current.settings.turnstile_site_key)
    setSecret('')
    void qc.invalidateQueries({ queryKey: [...keys.forms(site.id), 'turnstile'] })
    save.reset()
    turnOff.reset()
    setConflict(null)
  }
  const conflictApplyMine = () => {
    if (!conflict) return
    if (conflict.action === 'off') turnOff.mutate(conflict.current.version ?? '')
    else save.mutate(conflict.current.version ?? '')
  }

  const preview = useMutation({
    mutationFn: () => formsTurnstileApi.preview(site.id),
    onSuccess: (p) => {
      setPlan(p)
      // The preview may clear an expired intent; refresh the status so a later failed preview
      // does not fall back to the warning from the sheet was first opened.
      void qc.invalidateQueries({ queryKey: [...keys.forms(site.id), 'turnstile'] })
    },
    onError: (err) => {
      setPlan(null)
      setPreviewError(err)
    },
    onSettled: () => {
      previewLock.current = false
    },
  })
  const apply = useMutation({
    mutationFn: (confirm: string) => formsTurnstileApi.apply(site.id, confirm),
  })
  const turnOff = useMutation({
    mutationFn: (version: string) => formsApi.save(site.id, { settings: { ...editable(forms), turnstile_site_key: '' } }, version),
    onSuccess: async () => {
      setConfirmOff(false)
      setConflict(null)
      toast(t('forms.turnstile.offSaved'))
      await refresh()
      onClose()
    },
    onError: (err) => {
      setConfirmOff(false)
      if (onFormsConflict(err, 'off')) return
      toast(errorMessage(t, err), 'error')
    },
  })
  const test = useMutation({
    mutationFn: () => formsTurnstileApi.test(site.id, { site_key: siteKey.trim(), secret: secret.trim() }),
    onSuccess: () => toast(t('forms.turnstile.testOk')),
    onError: (err) => toast(errorMessage(t, err), 'error'),
  })
  const save = useMutation({
    mutationFn: (version: string) => {
      const trimmedKey = siteKey.trim()
      const trimmedSecret = secret.trim()
      return formsApi.save(site.id, {
        settings: {
          ...editable(forms),
          turnstile_site_key: trimmedKey,
          ...(trimmedSecret ? { turnstile_secret: trimmedSecret } : {}),
        },
      }, version)
    },
    onSuccess: async () => {
      setConflict(null)
      toast(t('forms.turnstile.saved'))
      await refresh()
      onClose()
    },
    onError: (err) => {
      if (onFormsConflict(err, 'save')) return
      toast(errorMessage(t, err), 'error')
    },
  })

  const keyChanged = siteKey.trim() !== status.site_key || secret.trim() !== ''
  // A key without its secret would hold back every message; another key needs its own secret.
  const canSave = siteKey.trim() !== '' && !save.isPending && (secret.trim() !== '' || (status.secret_set && siteKey.trim() === status.site_key))
  const canTest = !test.isPending && (secret.trim() !== '' || status.secret_set)
  const busy = preview.isPending || apply.isPending || turnOff.isPending || test.isPending || save.isPending

  function runPreview() {
    if (previewLock.current || busy) return
    previewLock.current = true
    setPreviewError(null)
    preview.mutate()
  }

  async function runApply() {
    if (!plan) return
    const result = await apply.mutateAsync(plan.confirm)
    setConfirmApply(false)
    setApplied({
      widget: result.assignment?.widget_name || plan.widget_name,
      account: result.assignment?.account_label || plan.account_label,
      domains: plan.new_domains,
    })
    await refresh()
  }

  if (applied) {
    return (
      <div className="grid grid-cols-[minmax(0,1fr)] gap-4 text-sm">
        {!forms.enabled && <FormsOffNotice onEnableForms={onEnableForms} />}
        <section role="status" className="grid grid-cols-[minmax(0,1fr)] gap-4 border p-4 text-sm">
          <div className="flex items-start gap-3">
            <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-[color-mix(in_oklab,var(--status-ok)_14%,transparent)] text-[var(--status-ok-fg)]">
              <CheckCircle2 aria-hidden="true" className="size-5" />
            </span>
            <div className="grid min-w-0 gap-0.5">
              <p className="font-medium">{t('forms.turnstile.enabled')}</p>
              {applied.account && (
                <p className="text-muted-foreground flex min-w-0 items-center gap-1.5 text-xs">
                  <Cloud aria-hidden="true" className="size-3.5 shrink-0" />
                  <span className="min-w-0 break-all">{applied.account}</span>
                </p>
              )}
            </div>
          </div>
          <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2">
            <dt className="text-muted-foreground flex items-center gap-1.5">
              <ShieldCheck aria-hidden="true" className="size-3.5 shrink-0" />
              {t('forms.turnstile.plan.widget')}
            </dt>
            <dd className="min-w-0 font-medium break-words">{applied.widget}</dd>
            <dt className="text-muted-foreground flex items-start gap-1.5">
              <Globe aria-hidden="true" className="mt-0.5 size-3.5 shrink-0" />
              {t('forms.turnstile.result.domains')}
            </dt>
            <dd className="min-w-0">
              {applied.domains.length > 0 ? (
                <ul className="grid gap-1">
                  {applied.domains.map((domain) => (
                    <li key={domain} className="min-w-0">
                      <code className="bg-muted px-1.5 py-0.5 text-xs break-all">{domain}</code>
                    </li>
                  ))}
                </ul>
              ) : (
                <span className="text-muted-foreground">{t('forms.turnstile.plan.none')}</span>
              )}
            </dd>
          </dl>
          <div>
            <Button type="button" onClick={onClose}>
              {t('common.done')}
            </Button>
          </div>
        </section>
      </div>
    )
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4 text-sm">
      {conflict && (
        <ConflictNotice changes={conflict.changes} onReload={conflictReload} onApplyMine={conflictApplyMine} busy={save.isPending || turnOff.isPending} />
      )}
      <p className="text-muted-foreground flex items-start gap-2">
        <ShieldCheck aria-hidden="true" className="text-primary mt-0.5 size-5 shrink-0" />
        {t('forms.turnstile.desc')}
      </p>
      {!forms.enabled && <FormsOffNotice onEnableForms={onEnableForms} />}
      <ProblemNotice problem={status.problem} />
      {(plan ? plan.orphan_warning : status.orphan_warning) && (
        <Notice kind="warn">
          <p>{t('forms.turnstile.orphanWarning')}</p>
        </Notice>
      )}

      {status.enabled && (
        <section className="grid grid-cols-[minmax(0,1fr)] gap-3 border p-4" aria-label={t('forms.turnstile.statusOn')}>
          <Notice kind="ok">
            <p>{t('forms.turnstile.statusOn')}</p>
            <p className="text-xs break-all">
              {t('forms.turnstile.siteKey')}: <code>{status.site_key}</code>
            </p>
            {status.assignment && (
              <p className="text-xs">
                {t('forms.turnstile.assignment', {
                  widget: status.assignment.widget_name,
                  account: status.assignment.account_label || status.assignment.account_id,
                })}
              </p>
            )}
          </Notice>
          <div>
            <Button type="button" variant="outline" disabled={turnOff.isPending} onClick={() => setConfirmOff(true)}>
              {t('forms.turnstile.turnOff')}
            </Button>
          </div>
        </section>
      )}

      <section className="grid grid-cols-[minmax(0,1fr)] gap-3 border p-4" aria-label={t('forms.turnstile.cloudflare.title')}>
        <h3 className="font-medium">{t('forms.turnstile.cloudflare.title')}</h3>
        {!status.cloudflare.configured ? (
          <Notice>
            <p>{t('forms.turnstile.cloudflare.none')}</p>
            <Link to="/settings/cloudflare" className="w-fit font-medium underline underline-offset-4">
              {t('forms.turnstile.cloudflare.connect')}
            </Link>
          </Notice>
        ) : !status.cloudflare.ready ? (
          <Notice kind="warn">
            <p>{t('forms.turnstile.cloudflare.notReady', { reason: codeText(t, status.cloudflare.reason ?? '') })}</p>
            <Link to="/settings/cloudflare" className="w-fit font-medium underline underline-offset-4">
              {t('forms.turnstile.cloudflare.connect')}
            </Link>
          </Notice>
        ) : (
          <>
            <p className="text-muted-foreground text-xs">
              {t('forms.turnstile.cloudflare.account', { account: status.cloudflare.account_label || status.cloudflare.account_id || '' })}
            </p>
            <p className="text-muted-foreground text-xs">{t('forms.turnstile.cloudflare.shared')}</p>
            <div className="flex flex-wrap gap-2">
              <Button type="button" variant="outline" disabled={busy} aria-busy={preview.isPending || undefined} onClick={runPreview}>
                {preview.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
                {preview.isPending ? t('forms.turnstile.cloudflare.checking') : t('forms.turnstile.cloudflare.preview')}
              </Button>
            </div>
            {preview.isPending && !plan && <PlanLoading />}
            {preview.isPending && plan && (
              <div className="relative" aria-busy="true">
                <PlanCard plan={plan} busy onApply={() => {}} />
                <div className="bg-background/60 absolute inset-0 grid place-items-center">
                  <RefreshCw aria-hidden="true" className="text-primary size-6 animate-spin motion-reduce:animate-none" />
                  <span className="sr-only">{t('forms.turnstile.cloudflare.checking')}</span>
                </div>
              </div>
            )}
            {!preview.isPending && previewError !== null && <ErrorAlert message={cloudflareErrorText(t, previewError)} />}
            {!preview.isPending && previewError === null && plan && (
              <PlanCard
                plan={plan}
                busy={busy}
                onApply={() => {
                  if (!busy) setConfirmApply(true)
                }}
              />
            )}
          </>
        )}
      </section>

      <section className="grid grid-cols-[minmax(0,1fr)] gap-4 border p-4" aria-label={t('forms.turnstile.manual.title')}>
        <div className="grid grid-cols-[minmax(0,1fr)] gap-1">
          <h3 className="font-medium">{t('forms.turnstile.manual.title')}</h3>
          <p className="text-muted-foreground text-xs">{t('forms.turnstile.manual.desc')}</p>
        </div>
        <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5">
          <p className="text-muted-foreground text-xs">{t('forms.turnstile.manual.domains')}</p>
          <p className="flex flex-wrap gap-1.5">
            {status.domains.map((d) => (
              <code key={d} className="bg-muted px-1.5 py-0.5 text-xs break-all">
                {d}
              </code>
            ))}
          </p>
          <div>
            <Button asChild variant="outline" size="sm" className="w-fit max-sm:w-full">
              <a href={TURNSTILE_URL} target="_blank" rel="noopener noreferrer">
                {t('forms.turnstile.manual.open')}
                <ExternalLink aria-hidden="true" />
              </a>
            </Button>
          </div>
        </div>
        <Field
          id="turnstile-site-key"
          label={t('forms.turnstile.manual.siteKey')}
          autoCapitalize="none"
          spellCheck={false}
          maxLength={200}
          value={siteKey}
          onChange={(e) => setSiteKey(e.target.value)}
        />
        <SecretField
          id="turnstile-secret"
          autoComplete="off"
          label={t('forms.turnstile.manual.secret')}
          stored={status.secret_set}
          maxLength={500}
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
        />
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" disabled={!canTest || busy} aria-busy={test.isPending || undefined} onClick={() => test.mutate()}>
            {test.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
            {test.isPending ? t('forms.turnstile.manual.testing') : t('forms.turnstile.manual.test')}
          </Button>
          <Button type="button" disabled={!canSave || busy || !keyChanged} aria-busy={save.isPending || undefined} onClick={() => save.mutate(forms.version ?? '')}>
            {save.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
            {save.isPending ? t('forms.turnstile.manual.saving') : t('forms.turnstile.manual.save')}
          </Button>
        </div>
      </section>

      <ConfirmDialog
        open={confirmOff}
        onOpenChange={(o) => !o && setConfirmOff(false)}
        title={t('forms.turnstile.turnOffTitle')}
        description={<p>{t('forms.turnstile.turnOffDesc')}</p>}
        confirmLabel={t('forms.turnstile.turnOff')}
        onConfirm={async () => {
          turnOff.mutate(forms.version ?? '')
        }}
      />
      <ConfirmDialog
        open={confirmApply && plan !== null}
        onOpenChange={(o) => !o && setConfirmApply(false)}
        title={t('forms.turnstile.cloudflare.confirmTitle', { widget: plan?.widget_name ?? '' })}
        description={<p>{t('forms.turnstile.cloudflare.confirmDesc', { widget: plan?.widget_name ?? '', domains: plan ? domainsText(t, plan.new_domains) : '' })}</p>}
        confirmLabel={t('forms.turnstile.cloudflare.apply')}
        busyLabel={appliedLabel(t, plan)}
        errorText={(err) => cloudflareErrorText(t, err)}
        onConfirm={runApply}
      />
    </div>
  )
}
