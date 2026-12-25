import { useEffect, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, ChevronRight, CornerDownRight, Equal, ExternalLink, MoreHorizontal, Pencil, Plus, RefreshCw, Star, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { keys, siteApi, useCloudflareSite, useDomainTwin, useSites, useSystem } from '@/api/hooks'
import { putQueryData } from '@/api/cache'
import type { CloudflareSiteStatus, Domain, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { conflictCurrent, keyedChanges } from '@/lib/conflict'
import { bareDomain, validDomain } from '@/lib/domain'
import { formatDateTime } from '@/lib/format'
import { sameValue } from '@/lib/merge'
import { BeforeAfter } from '@/ui/before-after'
import { BrandIcon } from '@/ui/brand-icon'
import { ConfirmDialog } from '@/ui/confirm'
import { ConflictNotice } from '@/ui/conflict'
import { DomainInput, domainProblem } from '@/ui/domain-input'
import { ErrorAlert, Field, Section } from '@/ui/form'
import { Select } from '@/ui/select'
import { Status } from '@/ui/status'
import { Steps } from '@/ui/steps'
import { useToast } from '@/ui/toast'
import { invalidateSites, showSite, useRefreshSite } from './common'
import { CloudflareSitePanel } from './CloudflarePanel'
import { DomainState, dnsRetryDelayMs } from './DomainSetup'

type Row = { name: string; primary: boolean; redirect: boolean }
const rowsOf = (site: Site): Row[] => site.domains.map((d) => ({ name: d.name, primary: d.primary, redirect: d.redirect }))

/** Everything about a site's addresses: which names it answers to, DNS and SSL. */
export function DomainsSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  // What the installation can do decides which lines appear: know it first, so that nothing
  // moves under the pointer afterwards.
  const system = useSystem()
  return (
    <StackableSheet open={open} onOpenChange={(o) => !o && onClose()} title={t('domains.title')} size="lg" loading={open && system.isPending}>
      {open && !system.isPending && <Domains site={site} />}
    </StackableSheet>
  )
}

function Domains({ site }: { site: Site }) {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const refresh = useRefreshSite(site.id)
  const system = useSystem()
  const cloudflare = useCloudflareSite(site.id)
  const [adding, setAdding] = useState(false)
  const [changing, setChanging] = useState(false)
  const [cloud, setCloud] = useState(false)
  const [removing, setRemoving] = useState<Domain | null>(null)
  const [promoting, setPromoting] = useState<Domain | null>(null)
  const [conflict, setConflict] = useState<{ base: Row[]; attempt: Row[]; current: Site; changes: string[] } | null>(null)

  const mergeRows = (base: Row[], local: Row[], current: Row[]): Row[] => {
    const out = current.map((r) => ({ ...r }))
    for (const b of base) {
      if (!local.some((r) => r.name === b.name)) {
        const at = out.findIndex((r) => r.name === b.name)
        if (at >= 0) out.splice(at, 1)
      }
    }
    for (const l of local) {
      const b = base.find((r) => r.name === l.name)
      if (!b || !sameValue(b, l)) {
        const at = out.findIndex((r) => r.name === l.name)
        if (at >= 0) out[at] = { ...l }
        else out.push({ ...l })
      }
    }
    return out
  }

  const apply = async (domains: Row[], version = site.details_version ?? '', baseRows = rowsOf(site), keepOpen = false) => {
    setConflict(null)
    try {
      await siteApi.update(site.id, { domains, details_version: version })
      await refresh()
      void qc.invalidateQueries({ queryKey: keys.cloudflareSite(site.id) })
      toast(t('common.saved'))
    } catch (e) {
      const cur = conflictCurrent<{ site: Site }>(e)
      if (cur?.site) {
        const currentRows = rowsOf(cur.site)
        setConflict({
          base: baseRows,
          attempt: domains,
          current: cur.site,
          changes: keyedChanges(t, baseRows, currentRows, (r) => r.name, (r) => r.name, t('new.domain')),
        })
        if (!keepOpen) {
          setChanging(false)
          setRemoving(null)
          setPromoting(null)
        }
        throw e
      }
      toast(errorMessage(t, e), 'error')
      throw e
    }
  }
  const reloadConflict = () => {
    if (!conflict) return
    putQueryData(qc, keys.site(site.id), conflict.current)
    void invalidateSites(qc)
    setAdding(false)
    setChanging(false)
    setRemoving(null)
    setPromoting(null)
    setConflict(null)
  }
  const applyMine = async () => {
    if (!conflict) return
    const currentRows = rowsOf(conflict.current)
    const merged = mergeRows(conflict.base, conflict.attempt, currentRows)
    setConflict(null)
    try {
      await apply(merged, conflict.current.details_version ?? '', currentRows)
      setAdding(false)
      setChanging(false)
      setRemoving(null)
      setPromoting(null)
    } catch {
      /* the newer conflict is stored by apply; the form stays open */
    }
  }
  const show = (r: { site: Site }) => showSite(qc, r.site)
  const check = useMutation({
    mutationFn: () => siteApi.checkDomains(site.id),
    onSuccess: (r) => {
      show(r)
      toast(t('domains.checked'))
    },
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  const failedDomains = site.domains.some((d) => d.dns_state === 'error') ? site.domains : undefined
  const runCheck = check.mutate
  useEffect(() => {
    if (!failedDomains) return
    const timer = window.setTimeout(() => runCheck(), dnsRetryDelayMs)
    return () => window.clearTimeout(timer)
  }, [failedDomains, runCheck])
  const retry = useMutation({
    mutationFn: (domain: string) => siteApi.retryCertificate(site.id, domain),
    onSuccess: (r) => {
      show(r)
      toast(t('ssl.requested'))
    },
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  const toggle = useMutation({
    mutationFn: (d: Domain) => apply(rowsOf(site).map((r) => (r.name === d.name ? { ...r, redirect: !d.redirect } : r))),
  })
  // An apex without its www (sites made before www came by itself): one click adds it, forwarding.
  const sites = useSites()
  const bare = site.domains.find((d) => d.apex && !site.domains.some((x) => x.name === `www.${d.name}`))
  const www = bare ? { name: `www.${bare.name}`, display: `www.${bare.display}` } : null
  const offerWww = !!www && sites.isSuccess && site.domains.length < 20 && !domainProblem(t, www.name, sites.data.filter((x) => x.id !== site.id))
  const addWww = useMutation({
    mutationFn: () => apply([...rowsOf(site), { name: www!.name, primary: false, redirect: true }]),
    onSuccess: () => check.mutate(),
  })
  const checkedAt = Math.max(0, ...site.domains.map((d) => d.checked_at ?? 0))
  const managed = !!system.data && system.data.proxy !== 'none'

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-7">
      {conflict && (
        <ConflictNotice
          changes={conflict.changes}
          onReload={reloadConflict}
          onApplyMine={() => void applyMine()}
          busy={false}
        />
      )}
      <Section
        title={t('domains.list')}
        action={
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" size="sm" disabled={check.isPending} onClick={() => check.mutate()}>
              <RefreshCw aria-hidden="true" className={check.isPending ? 'animate-spin' : ''} />
              {t('domains.checkNow')}
            </Button>
            <Button size="sm" onClick={() => setAdding(true)}>
              <Plus aria-hidden="true" />
              {t('domains.add')}
            </Button>
          </div>
        }
      >
        <ul aria-label={t('domains.list')} className="divide-y border-y">
          {site.domains.map((d) => (
            <li key={d.name} className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2 px-4 py-3">
                <div className="flex items-center gap-2">
                  <Role domain={d} />
                  <a
                    href={`https://${d.name}/`}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex min-w-0 max-w-full items-center gap-1 text-sm font-medium break-all hover:underline"
                  >
                    {d.display}
                    <ExternalLink aria-hidden="true" className="text-muted-foreground size-3.5 shrink-0" />
                  </a>
                  <div className="ms-auto flex shrink-0 items-center gap-1">
                    {d.primary ? (
                      <Button variant="outline" size="sm" aria-label={t('domains.change')} onClick={() => setChanging(true)}>
                        <Pencil aria-hidden="true" />
                        <span className="max-sm:hidden">{t('domains.change')}</span>
                      </Button>
                    ) : (
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <Button variant="ghost" size="icon" className="size-8 shrink-0" aria-label={t('domains.actions', { domain: d.display })}>
                            <MoreHorizontal aria-hidden="true" />
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuItem onSelect={() => setPromoting(d)}>
                            <Star />
                            {t('domains.makePrimary')}
                          </DropdownMenuItem>
                          <DropdownMenuItem onSelect={() => toggle.mutate(d)}>
                            <ArrowRight />
                            {d.redirect ? t('domains.stopRedirect') : t('domains.startRedirect')}
                          </DropdownMenuItem>
                          <DropdownMenuSeparator />
                          <DropdownMenuItem variant="destructive" onSelect={() => setRemoving(d)}>
                            <Trash2 />
                            {t('domains.remove')}
                          </DropdownMenuItem>
                        </DropdownMenuContent>
                      </DropdownMenu>
                    )}
                  </div>
                </div>
                <DomainState
                  siteId={site.id}
                  domain={d}
                  ips={system.data?.public_ips ?? []}
                  managed={managed}
                  cloudflare={cloudflare.data}
                  busy={retry.isPending && retry.variables === d.name}
                  onRetry={() => retry.mutate(d.name)}
                />
            </li>
          ))}
        </ul>
        {offerWww && www && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
            <span className="min-w-0 break-words">{t('domains.wwwMissing', { domain: www.display })}</span>
            <Button variant="outline" size="sm" disabled={addWww.isPending} onClick={() => addWww.mutate()}>
              <Plus aria-hidden="true" />
              {t('domains.wwwAdd')}
            </Button>
          </div>
        )}
        {checkedAt > 0 && <p className="text-muted-foreground text-xs">{t('domains.checkedAt', { time: formatDateTime(lang, checkedAt) })}</p>}
        {system.data && !managed && <p className="text-muted-foreground text-xs">{t('domains.noProxy')}</p>}
      </Section>

      {cloudflare.isError && (
        <Section title={t('settings.nav.cloudflare')}>
          <ErrorAlert message={cloudflareErrorText(t, cloudflare.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void cloudflare.refetch()}>
            {t('common.retry')}
          </Button>
        </Section>
      )}
      {cloudflare.data?.configured && <CloudflareRow status={cloudflare.data} onOpen={() => setCloud(true)} />}

      <StackableSheet open={adding} onOpenChange={setAdding} title={t('domains.add')} size="md">
        {adding && (
          <AddDomain
            site={site}
            ips={system.data?.public_ips ?? []}
            cloudflare={cloudflare.data}
            managed={managed}
            retrying={retry.isPending}
            onRetry={(name) => retry.mutate(name)}
            checking={check.isPending}
            onCheck={() => check.mutate()}
            conflict={adding && conflict ? conflict : null}
            onReloadConflict={reloadConflict}
            onApplyMineConflict={() => void applyMine()}
            conflictBusy={false}
            onAdd={(rows) => apply([...rowsOf(site), ...rows], site.details_version ?? '', rowsOf(site), true)}
            onClose={() => setAdding(false)}
          />
        )}
      </StackableSheet>
      <StackableSheet open={changing} onOpenChange={setChanging} title={t('domains.change')} size="md">
        {changing && <ChangeDomain site={site} onApply={(rows) => apply(rows, site.details_version ?? '', rowsOf(site), false)} onClose={() => setChanging(false)} />}
      </StackableSheet>
      <StackableSheet open={cloud} onOpenChange={setCloud} title={t('settings.nav.cloudflare')} size="md">
        {cloud && cloudflare.data && <CloudflareSitePanel siteId={site.id} status={cloudflare.data} />}
      </StackableSheet>
      <ConfirmDialog
        open={!!promoting}
        onOpenChange={(o) => !o && setPromoting(null)}
        title={t('domains.makePrimary')}
        confirmLabel={t('domains.makePrimary')}
        description={<p>{t('domains.makePrimaryExplain', { domain: promoting?.display ?? '' })}</p>}
        onConfirm={() =>
          apply(rowsOf(site).map((r) => (r.name === promoting?.name ? { ...r, primary: true, redirect: false } : r.primary ? { ...r, primary: false, redirect: true } : r)))
        }
      />
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(null)}
        title={t('domains.remove')}
        confirmLabel={t('domains.remove')}
        destructive
        requireText={removing?.display}
        description={<p>{t('domains.removeExplain', { domain: removing?.display ?? '' })}</p>}
        onConfirm={() => apply(rowsOf(site).filter((r) => r.name !== removing?.name))}
      />
    </div>
  )
}

/** "Also answer www.example.com": the twin of a registrable name, added as an address that
 * forwards to the main one. */
export function AlsoWww({ domain, checked, disabled, onChange }: { domain: string; checked: boolean; disabled?: boolean; onChange: (checked: boolean) => void }) {
  const { t } = useI18n()
  return (
    <label className="flex cursor-pointer items-start gap-2 text-sm pointer-coarse:min-h-11 pointer-coarse:items-center">
      <input type="checkbox" className="accent-primary mt-0.5 size-5 shrink-0 pointer-coarse:mt-0" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      <span className="min-w-0 break-words">
        {t('domains.alsoWww', { domain })}
        <span className="text-muted-foreground block text-xs">{t('domains.role.redirect')}</span>
      </span>
    </label>
  )
}

/** What an address does, as a sign: the main one, forwards to it, or shows the same site. */
function Role({ domain: d }: { domain: Domain }) {
  const { t } = useI18n()
  const text = t(d.primary ? 'domains.role.primary' : d.redirect ? 'domains.role.redirect' : 'domains.role.same')
  const Icon = d.primary ? Star : d.redirect ? CornerDownRight : Equal
  return (
    <span title={text} className={d.primary ? 'text-primary shrink-0' : 'text-muted-foreground shrink-0'}>
      <Icon aria-hidden="true" className={d.primary ? 'size-4 fill-current' : 'size-4'} />
      <span className="sr-only">{text}</span>
    </span>
  )
}

/** One line about Cloudflare; the details and actions are in their own sheet. */
function CloudflareRow({ status, onOpen }: { status: CloudflareSiteStatus; onOpen: () => void }) {
  const { t } = useI18n()
  const found = status.domains.filter((d) => d.zone_found).length
  const attention =
    status.missing_permissions.length > 0 || status.account_problems.length > 0 || status.last_purge?.status === 'failed' || status.domains.some((d) => d.warnings.length > 0)
  return (
    <button
      type="button"
      onClick={onOpen}
      className="hover:bg-accent/60 focus-visible:ring-ring/50 flex min-h-14 w-full items-center gap-3 border-y px-4 py-3 text-start outline-none focus-visible:ring-[3px]"
    >
      <BrandIcon name="cloudflare" />
      <span className="grid min-w-0 flex-1">
        <span className="text-sm font-medium">{t('settings.nav.cloudflare')}</span>
        <span className="text-muted-foreground text-xs">{found ? t('cloudflare.found', { count: found, total: status.domains.length }) : t('cloudflare.foundNone')}</span>
      </span>
      {attention && <Status kind="warn">{t('cloudflare.attention')}</Status>}
      <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
    </button>
  )
}

/** Step 1: the address and what it does. Step 2: the DNS record it needs and whether it works. */
function AddDomain({
  site,
  ips,
  cloudflare,
  managed,
  retrying,
  onRetry,
  checking,
  onCheck,
  onAdd,
  onClose,
  conflict,
  onReloadConflict,
  onApplyMineConflict,
  conflictBusy,
}: {
  site: Site
  ips: string[]
  cloudflare?: CloudflareSiteStatus
  managed: boolean
  retrying: boolean
  onRetry: (name: string) => void
  checking: boolean
  onCheck: () => void
  onAdd: (rows: Row[]) => Promise<void>
  onClose: () => void
  conflict?: { changes: string[] } | null
  onReloadConflict: () => void
  onApplyMineConflict: () => void
  conflictBusy: boolean
}) {
  const { t } = useI18n()
  const primary = site.domains.find((d) => d.primary)
  const base = (primary?.name ?? '').replace(/^www\./, '')
  const [kind, setKind] = useState<'sub' | 'other'>('sub')
  const [value, setValue] = useState('')
  const [chosen, setChosen] = useState<boolean | null>(null)
  const [alsoWww, setAlsoWww] = useState(true)
  const [tried, setTried] = useState(false)
  const [known] = useState(() => site.domains.map((d) => d.name))
  const typed = bareDomain(value)
  const name = kind === 'other' || typed === base || typed.endsWith(`.${base}`) ? typed : `${typed}.${base}`
  const sites = useSites()
  const wrong = !typed || !validDomain(name) ? t('domains.invalid') : site.domains.some((d) => d.name === name || d.display === name) ? t('domains.exists', { domain: name }) : domainProblem(t, name, sites.data ?? [])
  const twin = useDomainTwin(wrong ? '' : name)
  const twinName = twin.data?.twin ?? ''
  // www.<apex> beside its apex (or the other way round) is the same address spelt twice: it
  // forwards unless the owner chooses otherwise.
  const redirect = chosen ?? (!!twinName && site.domains.some((d) => d.primary && d.name === twinName))
  const offerWww = !!twinName && !!twin.data?.twin_free && site.domains.length < 19
  const add = useMutation({
    mutationFn: () =>
      onAdd([{ name, primary: false, redirect }, ...(offerWww && alsoWww ? [{ name: twinName, primary: false, redirect: true }] : [])]),
    onSuccess: () => onCheck(),
  })
  const edit = (next: string) => {
    if (next === value) return
    setValue(next)
    setTried(false)
    setChosen(null)
    add.reset()
  }
  // The server may store another spelling of the name (punycode), so look for what is new.
  const fresh = add.isSuccess ? site.domains.filter((d) => !known.includes(d.name)) : []
  const added = fresh.find((d) => d.name === name || d.display === name) ?? fresh[0]

  if (add.isSuccess)
    return (
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        <Steps step={2} labels={[t('domains.step.address'), t('domains.step.dns')]} />
        {added && (
          <>
            <p className="text-sm font-medium break-all">{t('domains.added', { domain: added.display })}</p>
            <DomainState siteId={site.id} domain={added} ips={ips} managed={managed} cloudflare={cloudflare} busy={retrying} onRetry={() => onRetry(added.name)} />
          </>
        )}
        <p className="text-muted-foreground text-xs">{t('domains.later')}</p>
        <div className="flex flex-wrap gap-2">
          <Button onClick={onClose}>{t('common.done')}</Button>
          <Button variant="outline" disabled={checking} onClick={onCheck}>
            <RefreshCw aria-hidden="true" className={checking ? 'animate-spin' : ''} />
            {t('domains.checkNow')}
          </Button>
        </div>
      </div>
    )
  return (
    <form
      noValidate
      className="grid grid-cols-[minmax(0,1fr)] gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        setTried(true)
        if (!wrong) add.mutate()
      }}
    >
      <Steps step={1} labels={[t('domains.step.address'), t('domains.step.dns')]} />
      <div className="grid gap-1.5">
        <Label htmlFor="domain-kind">{t('domains.kind')}</Label>
        <Select
          className="w-full min-w-0"
          id="domain-kind"
          value={kind}
          onChange={(next) => setKind(next as 'sub' | 'other')}
          options={[
            { value: 'sub', label: t('domains.kind.sub') },
            { value: 'other', label: t('domains.kind.other') },
          ]}
        />
      </div>
      {kind === 'sub' ? (
        <Field
          id="domain-name"
          label={t('domains.kind.sub')}
          placeholder={'www'}
          hint={typed ? name : `www.${base}`}
          error={tried ? wrong : ''}
          autoCapitalize="none"
          autoComplete="off"
          spellCheck={false}
          value={value}
          onChange={(e) => edit(e.target.value)}
          onBlur={() => typed && setTried(true)}
        />
      ) : (
        <DomainInput id="domain-name" label={t('new.domain')} error={tried ? wrong : ''} value={value} onChange={edit} onSettled={() => setTried(true)} />
      )}
      <div className="grid gap-1.5">
        <Label htmlFor="domain-role">{t('domains.role')}</Label>
        <Select
          className="w-full min-w-0"
          id="domain-role"
          value={redirect ? 'redirect' : 'same'}
          onChange={(next) => setChosen(next === 'redirect')}
          options={[
            { value: 'same', label: t('domains.role.same') },
            { value: 'redirect', label: t('domains.role.redirect') },
          ]}
        />
        <p className="text-muted-foreground text-xs">{t('domains.addHint')}</p>
      </div>
      {offerWww && twin.data && <AlsoWww domain={twin.data.twin_display} checked={alsoWww} disabled={add.isPending} onChange={setAlsoWww} />}
      {conflict ? (
        <ConflictNotice changes={conflict.changes} onReload={onReloadConflict} onApplyMine={onApplyMineConflict} busy={conflictBusy || add.isPending} />
      ) : (
        <ErrorAlert message={add.isError ? errorMessage(t, add.error) : ''} />
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={add.isPending}>
          {t('domains.addNext')}
          <ArrowRight aria-hidden="true" />
        </Button>
        <Button type="button" variant="ghost" disabled={add.isPending} onClick={onClose}>
          {t('common.cancel')}
        </Button>
      </div>
    </form>
  )
}

/** Moves the site to another main address; shows what becomes of both before anything changes. */
function ChangeDomain({ site, onApply, onClose }: { site: Site; onApply: (rows: Row[]) => Promise<void>; onClose: () => void }) {
  const { t } = useI18n()
  const old = site.domains.find((d) => d.primary)
  const [value, setValue] = useState(old?.display ?? '')
  const [keep, setKeep] = useState(true)
  const [tried, setTried] = useState(false)
  const [asking, setAsking] = useState(false)
  const name = bareDomain(value)
  const sites = useSites()
  // Another address of this site may become the main one; one of another site may not.
  const same = name === old?.name || name === old?.display
  const wrong = same ? '' : domainProblem(t, name, (sites.data ?? []).filter((x) => x.id !== site.id))
  async function change() {
    const others = rowsOf(site).filter((r) => !r.primary && r.name !== name)
    const previous = keep && old ? [{ name: old.name, primary: false, redirect: true }] : []
    await onApply([{ name, primary: true, redirect: false }, ...previous, ...others])
    onClose()
  }
  const picture = (
    <BeforeAfter
      label={t('domains.change')}
      before={t('change.now')}
      after={t('change.after')}
      rows={[{ key: 'primary', from: <span data-value="">{old?.display}</span>, to: name }]}
    />
  )
  return (
    <form
      noValidate
      className="grid grid-cols-[minmax(0,1fr)] gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        setTried(true)
        if (!wrong && !same) setAsking(true)
      }}
    >
      <DomainInput
        id="new-primary"
        label={t('domains.role.primary')}
        error={tried ? wrong : ''}
        value={value}
        onChange={(next) => {
          if (next === value) return
          setValue(next)
          setTried(false)
        }}
        onSettled={() => setTried(true)}
      />
      {!wrong && !same && (
        <>
          {picture}
          <label className="flex cursor-pointer items-start gap-2 text-sm pointer-coarse:min-h-11 pointer-coarse:items-center">
            <input type="checkbox" className="accent-primary mt-0.5 size-5 shrink-0 pointer-coarse:mt-0" checked={keep} onChange={(e) => setKeep(e.target.checked)} />
            {t('domains.keepOld', { domain: old?.display ?? '' })}
          </label>
        </>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={same}>
          {t('domains.change')}
        </Button>
        <Button type="button" variant="ghost" onClick={onClose}>
          {t('common.cancel')}
        </Button>
      </div>
      <ConfirmDialog
        open={asking}
        onOpenChange={setAsking}
        title={t('domains.changeTitle')}
        confirmLabel={t('domains.change')}
        destructive
        description={
          <>
            {picture}
            <p>{t(keep ? 'domains.changeForwards' : 'domains.changeStops', { domain: old?.display ?? '' })}</p>
            <p>{t('domains.changeDns', { domain: name })}</p>
          </>
        }
        onConfirm={change}
      />
    </form>
  )
}
