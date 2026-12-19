import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, ShieldCheck } from 'lucide-react'
import { Link } from 'react-router'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { formsApi, formsTurnstileApi, keys } from '@/api/hooks'
import type { FormsTurnstilePlan, Site, SiteForms, SiteFormsTurnstile } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText, codeText } from '@/lib/cloudflare'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert, Field } from '@/ui/form'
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

function PlanCard({ plan, onApply, busy }: { plan: FormsTurnstilePlan; onApply: () => void; busy: boolean }) {
  const { t } = useI18n()
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-3 border p-4 text-sm" aria-label={t('forms.turnstile.plan.title')}>
      <p className="font-medium">{t('forms.turnstile.plan.title')}</p>
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5">
        <dt className="text-muted-foreground">{t('forms.turnstile.plan.account')}</dt>
        <dd className="break-words">{plan.account_label || plan.account_id}</dd>
        <dt className="text-muted-foreground">{t('forms.turnstile.plan.widget')}</dt>
        <dd className="break-words">
          {plan.widget_name}
          {plan.new_widget ? ` · ${t('forms.turnstile.plan.action.create_widget', { widget: plan.widget_name })}` : ''}
        </dd>
      </dl>
      {!plan.new_widget && (
        <p className="text-muted-foreground text-xs">{t(`forms.turnstile.plan.action.${plan.action}`, { widget: plan.widget_name })}</p>
      )}
      <div className="grid grid-cols-[minmax(0,1fr)] gap-1">
        <p className="text-muted-foreground text-xs">{t('forms.turnstile.plan.oldDomains')}</p>
        <p className="break-words">{domainsText(t, plan.old_domains)}</p>
        <p className="text-muted-foreground text-xs">{t('forms.turnstile.plan.newDomains')}</p>
        <p className="break-words font-medium">{domainsText(t, plan.new_domains)}</p>
      </div>
      {plan.added_domains.length > 0 && <p className="text-xs">{t('forms.turnstile.plan.adding', { domains: plan.added_domains.join(', ') })}</p>}
      {plan.removed_domains.length > 0 && <p className="text-xs">{t('forms.turnstile.plan.removing', { domains: plan.removed_domains.join(', ') })}</p>}
      <div>
        <Button type="button" disabled={busy} onClick={onApply}>
          {t('forms.turnstile.cloudflare.apply')}
        </Button>
      </div>
    </section>
  )
}

/** Turnstile setup: one click through a connected Cloudflare account, or two keys by hand. */
export function TurnstileSheet({ site, forms, open, onClose }: { site: Site; forms: SiteForms; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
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
        {query.data && <TurnstileBody site={site} forms={forms} status={query.data} refresh={refresh} onClose={onClose} />}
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
}: {
  site: Site
  forms: SiteForms
  status: SiteFormsTurnstile
  refresh: () => Promise<void>
  onClose: () => void
}) {
  const { t } = useI18n()
  const toast = useToast()
  const [siteKey, setSiteKey] = useState(status.site_key)
  const [secret, setSecret] = useState('')
  const [plan, setPlan] = useState<FormsTurnstilePlan | null>(null)
  const [confirmApply, setConfirmApply] = useState(false)
  const [confirmOff, setConfirmOff] = useState(false)

  const preview = useMutation({
    mutationFn: () => formsTurnstileApi.preview(site.id),
    onSuccess: (p) => setPlan(p),
    onError: (err) => toast(cloudflareErrorText(t, err), 'error'),
  })
  const apply = useMutation({
    mutationFn: (confirm: string) => formsTurnstileApi.apply(site.id, confirm),
    // The plan stays: the dialog still names it while it closes.
    onSuccess: async () => {
      setConfirmApply(false)
      toast(t('forms.turnstile.enabled'))
      await refresh()
      onClose()
    },
    onError: (err) => {
      setConfirmApply(false)
      toast(cloudflareErrorText(t, err), 'error')
    },
  })
  const turnOff = useMutation({
    mutationFn: () => formsApi.save(site.id, { settings: { ...editable(forms), turnstile_site_key: '' } }),
    onSuccess: async () => {
      setConfirmOff(false)
      toast(t('forms.turnstile.offSaved'))
      await refresh()
      onClose()
    },
    onError: (err) => {
      setConfirmOff(false)
      toast(errorMessage(t, err), 'error')
    },
  })
  const test = useMutation({
    mutationFn: () => formsTurnstileApi.test(site.id, { site_key: siteKey.trim(), secret: secret.trim() }),
    onSuccess: () => toast(t('forms.turnstile.testOk')),
    onError: (err) => toast(errorMessage(t, err), 'error'),
  })
  const save = useMutation({
    mutationFn: () => {
      const trimmedKey = siteKey.trim()
      const trimmedSecret = secret.trim()
      return formsApi.save(site.id, {
        settings: {
          ...editable(forms),
          turnstile_site_key: trimmedKey,
          ...(trimmedSecret ? { turnstile_secret: trimmedSecret } : {}),
        },
      })
    },
    onSuccess: async () => {
      toast(t('forms.turnstile.saved'))
      await refresh()
      onClose()
    },
    onError: (err) => toast(errorMessage(t, err), 'error'),
  })

  const keyChanged = siteKey.trim() !== status.site_key || secret.trim() !== ''
  // A key without its secret would hold back every message; another key needs its own secret.
  const canSave = siteKey.trim() !== '' && !save.isPending && (secret.trim() !== '' || (status.secret_set && siteKey.trim() === status.site_key))
  const canTest = !test.isPending && (secret.trim() !== '' || status.secret_set)
  const busy = preview.isPending || apply.isPending || turnOff.isPending || test.isPending || save.isPending

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4 text-sm">
      <p className="text-muted-foreground flex items-start gap-2">
        <ShieldCheck aria-hidden="true" className="text-primary mt-0.5 size-5 shrink-0" />
        {t('forms.turnstile.desc')}
      </p>
      <ProblemNotice problem={status.problem} />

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
              <Button type="button" variant="outline" disabled={busy} onClick={() => preview.mutate()}>
                {t('forms.turnstile.cloudflare.preview')}
              </Button>
            </div>
            {plan && (
              <PlanCard
                plan={plan}
                busy={apply.isPending}
                onApply={() => {
                  if (plan.new_widget || plan.added_domains.length > 0 || plan.removed_domains.length > 0 || plan.action === 'unchanged') setConfirmApply(true)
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
        <Field
          id="turnstile-secret"
          type="password"
          autoComplete="off"
          label={t('forms.turnstile.manual.secret')}
          hint={status.secret_set && secret === '' ? t('forms.turnstile.manual.secretSet') : undefined}
          maxLength={500}
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
        />
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" disabled={!canTest || busy} onClick={() => test.mutate()}>
            {t('forms.turnstile.manual.test')}
          </Button>
          <Button type="button" disabled={!canSave || busy || !keyChanged} onClick={() => save.mutate()}>
            {t('forms.turnstile.manual.save')}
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
          turnOff.mutate()
        }}
      />
      <ConfirmDialog
        open={confirmApply && plan !== null}
        onOpenChange={(o) => !o && setConfirmApply(false)}
        title={t('forms.turnstile.cloudflare.confirmTitle', { widget: plan?.widget_name ?? '' })}
        description={<p>{t('forms.turnstile.cloudflare.confirmDesc', { widget: plan?.widget_name ?? '', domains: plan ? domainsText(t, plan.new_domains) : '' })}</p>}
        confirmLabel={t('forms.turnstile.cloudflare.apply')}
        onConfirm={async () => {
          if (plan) apply.mutate(plan.confirm)
        }}
      />
    </div>
  )
}
