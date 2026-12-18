import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, Check, ChevronRight, Cloud, ExternalLink, Lock, LockOpen, MoreHorizontal, Pencil, Plus, RefreshCw, RotateCw, Star, Trash2 } from 'lucide-react'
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
import { keys, siteApi, useCloudflareSite, useSystem } from '@/api/hooks'
import type { CloudflareSiteStatus, Domain, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { formatDateTime, formatTimestampDate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { ConfirmDialog } from '@/ui/confirm'
import { Copyable } from '@/ui/copyable'
import { ErrorAlert, Field, Section } from '@/ui/form'
import { Select } from '@/ui/select'
import { DomainBadge, domainDetail, Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { useRefreshSite } from './common'
import { CloudflareDnsFix } from './CloudflareDnsFix'
import { CloudflareSitePanel } from './CloudflarePanel'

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

  const apply = async (domains: Row[]) => {
    await siteApi.update(site.id, { domains })
    await refresh()
    void qc.invalidateQueries({ queryKey: keys.cloudflareSite(site.id) })
    toast(t('common.saved'))
  }
  const show = (r: { site: Site }) => {
    qc.setQueryData(keys.site(site.id), r.site)
    void qc.invalidateQueries({ queryKey: keys.sites, exact: true })
  }
  const check = useMutation({
    mutationFn: () => siteApi.checkDomains(site.id),
    onSuccess: (r) => {
      show(r)
      toast(t('domains.checked'))
    },
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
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
    onError: (e) => toast(errorMessage(t, e), 'error'),
  })
  const checkedAt = Math.max(0, ...site.domains.map((d) => d.checked_at ?? 0))
  const managed = !!system.data && system.data.proxy !== 'none'

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-7">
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
        <ul className="grid grid-cols-[minmax(0,1fr)] gap-3">
          {site.domains.map((d) => (
            <li key={d.name} className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3 rounded-xl border p-4">
              <div className="grid min-w-0 gap-1.5">
                <div className="flex flex-wrap items-start gap-2">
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
                      <Button variant="outline" size="sm" onClick={() => setChanging(true)}>
                        <Pencil aria-hidden="true" />
                        {t('domains.change')}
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
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                  <span className="text-muted-foreground flex items-center gap-1 text-xs">
                    {d.primary ? (
                      <>
                        <Star aria-hidden="true" className="size-3" />
                        {t('domains.role.primary')}
                      </>
                    ) : d.redirect ? (
                      <>
                        <ArrowRight aria-hidden="true" className="size-3" />
                        {t('domains.role.redirect')}
                      </>
                    ) : (
                      t('domains.role.same')
                    )}
                  </span>
                  <DomainBadge domain={d} />
                </div>
              </div>
              {domainDetail(t, d) && <p className="text-muted-foreground text-xs break-words">{domainDetail(t, d)}</p>}
              <SslRow domain={d} managed={managed} busy={retry.isPending && retry.variables === d.name} onRetry={() => retry.mutate(d.name)} />
              {(d.dns_state === 'nxdomain' || d.dns_state === 'mismatch') && (
                <DnsRecords siteId={site.id} domain={d} ips={system.data?.public_ips ?? []} cloudflare={cloudflare.data} />
              )}
            </li>
          ))}
        </ul>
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
            checking={check.isPending}
            onCheck={() => check.mutate()}
            onAdd={(row) => apply([...rowsOf(site), row])}
            onClose={() => setAdding(false)}
          />
        )}
      </StackableSheet>
      <StackableSheet open={changing} onOpenChange={setChanging} title={t('domains.change')} size="md">
        {changing && <ChangeDomain site={site} onApply={apply} onClose={() => setChanging(false)} />}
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

/** The certificate: valid until when, or what is wrong and what can be done about it. */
function SslRow({ domain: d, managed, busy, onRetry }: { domain: Domain; managed: boolean; busy: boolean; onRetry: () => void }) {
  const { t, lang } = useI18n()
  const valid = d.tls_state === 'ready'
  const problem = d.tls_state === 'pending' || d.tls_state === 'error'
  return (
    <div className="bg-muted/50 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg px-3 py-2 text-sm">
      {valid ? (
        <Lock aria-hidden="true" className="size-4 text-[var(--status-ok-fg)]" />
      ) : (
        <LockOpen aria-hidden="true" className={problem ? 'size-4 text-[var(--status-warn-fg)]' : 'text-muted-foreground size-4'} />
      )}
      <span className="grid min-w-0 flex-1 basis-48">
        <span className="font-medium">
          {valid ? t('ssl.valid') : d.tls_state === 'pending' ? t('ssl.pending') : d.tls_state === 'error' ? t('ssl.error') : t('ssl.unknown')}
        </span>
        <span className="text-muted-foreground text-xs">
          {valid
            ? t('ssl.validUntil', { date: formatTimestampDate(lang, d.tls_expires_at ?? 0), issuer: d.tls_issuer || '–' })
            : problem
              ? t('ssl.problemHint')
              : d.dns_state === 'nxdomain' || d.dns_state === 'mismatch'
                ? t('ssl.afterDns')
                : t('ssl.unknownHint')}
        </span>
      </span>
      {problem && managed && (
        <Button size="sm" variant="outline" disabled={busy} onClick={onRetry}>
          <RotateCw aria-hidden="true" className={busy ? 'animate-spin' : ''} />
          {busy ? t('ssl.requesting') : t('ssl.request')}
        </Button>
      )}
    </div>
  )
}

function DnsRecords({
  siteId,
  domain,
  ips,
  cloudflare,
}: {
  siteId: string
  domain: Pick<Domain, 'name' | 'display'>
  ips: string[]
  cloudflare?: CloudflareSiteStatus
}) {
  const { t } = useI18n()
  const [fix, setFix] = useState({ open: false, session: 0 })
  const linked =
    !!cloudflare?.configured && cloudflare.domains.some((d) => d.zone_found && d.domain.toLowerCase() === domain.name.toLowerCase())
  const fixControls = linked ? (
    <>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="w-fit max-sm:w-full"
        onClick={() => setFix((current) => ({ open: true, session: current.session + 1 }))}
      >
        <Cloud aria-hidden="true" />
        {t('cloudflare.dns.fix')}
      </Button>
      <CloudflareDnsFix
        key={fix.session}
        open={fix.open}
        session={fix.session}
        siteId={siteId}
        domain={domain.name}
        display={domain.display}
        onClose={() => setFix((current) => ({ ...current, open: false }))}
      />
    </>
  ) : null
  if (ips.length === 0)
    return (
      <div className="grid gap-2">
        <p className="text-muted-foreground text-xs">{t('domains.dnsNoIp')}</p>
        {fixControls}
      </div>
    )
  return (
    <div className="grid gap-2">
      <p className="text-xs">{t('domains.dnsHow')}</p>
      {ips.map((ip) => (
        <Copyable key={ip} label={t('domains.dnsRecord', { type: ip.includes(':') ? 'AAAA' : 'A', name: domain.display })} value={ip} />
      ))}
      {fixControls}
    </div>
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
      className="hover:bg-accent/60 focus-visible:ring-ring/50 flex min-h-14 w-full items-center gap-3 border px-4 py-3 text-start outline-none focus-visible:ring-[3px]"
    >
      <Cloud aria-hidden="true" className="text-muted-foreground size-5 shrink-0" />
      <span className="grid min-w-0 flex-1">
        <span className="text-sm font-medium">{t('settings.nav.cloudflare')}</span>
        <span className="text-muted-foreground text-xs">{found ? t('cloudflare.found', { count: found, total: status.domains.length }) : t('cloudflare.foundNone')}</span>
      </span>
      {attention && <Status kind="warn">{t('cloudflare.attention')}</Status>}
      <ChevronRight aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
    </button>
  )
}

const label = /^[\p{L}\p{N}](?:[\p{L}\p{N}-]{0,61}[\p{L}\p{N}])?$/u
const validName = (name: string) => name.length <= 253 && name.split('.').length > 1 && name.split('.').every((l) => label.test(l))
/** What is left of a pasted address: "https://Example.com/page" → "example.com". */
const bareName = (text: string) =>
  text
    .trim()
    .toLowerCase()
    .replace(/^[a-z]+:\/\//, '')
    .replace(/[/?#:].*$/, '')
    .replace(/\.$/, '')

/** Step 1: the address and what it does. Step 2: the DNS record it needs and whether it works. */
function AddDomain({
  site,
  ips,
  cloudflare,
  checking,
  onCheck,
  onAdd,
  onClose,
}: {
  site: Site
  ips: string[]
  cloudflare?: CloudflareSiteStatus
  checking: boolean
  onCheck: () => void
  onAdd: (row: Row) => Promise<void>
  onClose: () => void
}) {
  const { t } = useI18n()
  const primary = site.domains.find((d) => d.primary)
  const base = (primary?.name ?? '').replace(/^www\./, '')
  const [kind, setKind] = useState<'sub' | 'other'>('sub')
  const [value, setValue] = useState('')
  const [redirect, setRedirect] = useState(false)
  const [tried, setTried] = useState(false)
  const [known] = useState(() => site.domains.map((d) => d.name))
  const typed = bareName(value)
  const name = kind === 'other' || typed === base || typed.endsWith(`.${base}`) ? typed : `${typed}.${base}`
  const wrong = !typed || !validName(name) ? t('domains.invalid') : site.domains.some((d) => d.name === name || d.display === name) ? t('domains.exists', { domain: name }) : ''
  const add = useMutation({
    mutationFn: () => onAdd({ name, primary: false, redirect }),
    onSuccess: () => onCheck(),
  })
  // The server may store another spelling of the name (punycode), so look for what is new.
  const added = add.isSuccess ? site.domains.find((d) => !known.includes(d.name)) : undefined

  if (add.isSuccess)
    return (
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        <Steps step={2} />
        {added && (
          <>
            <div className="grid gap-1.5">
              <p className="text-sm font-medium break-all">{t('domains.added', { domain: added.display })}</p>
              <span>
                <DomainBadge domain={added} />
              </span>
            </div>
            {added.dns_state === 'ok' || added.dns_state === 'proxied' ? (
              <p className="text-muted-foreground text-sm">{t('domains.dnsDone')}</p>
            ) : (
              <DnsRecords siteId={site.id} domain={added} ips={ips} cloudflare={cloudflare} />
            )}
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
      <Steps step={1} />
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
      <Field
        id="domain-name"
        label={kind === 'sub' ? t('domains.kind.sub') : t('new.domain')}
        placeholder={kind === 'sub' ? 'www' : 'example.com'}
        hint={kind === 'sub' ? (typed ? name : `www.${base}`) : undefined}
        error={tried ? wrong : ''}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        value={value}
        onChange={(e) => {
          setValue(e.target.value)
          setTried(false)
          add.reset()
        }}
        onBlur={() => typed && setTried(true)}
      />
      <div className="grid gap-1.5">
        <Label htmlFor="domain-role">{t('domains.role')}</Label>
        <Select
          className="w-full min-w-0"
          id="domain-role"
          value={redirect ? 'redirect' : 'same'}
          onChange={(next) => setRedirect(next === 'redirect')}
          options={[
            { value: 'same', label: t('domains.role.same') },
            { value: 'redirect', label: t('domains.role.redirect') },
          ]}
        />
        <p className="text-muted-foreground text-xs">{t('domains.addHint')}</p>
      </div>
      <ErrorAlert message={add.isError ? errorMessage(t, add.error) : ''} />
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

function Steps({ step }: { step: 1 | 2 }) {
  const { t } = useI18n()
  return (
    <ol className="flex flex-wrap gap-x-5 gap-y-1 border-b pb-4 text-xs">
      {([1, 2] as const).map((n) => (
        <li key={n} aria-current={n === step ? 'step' : undefined} className={cn('flex items-center gap-2', n === step ? 'font-medium' : 'text-muted-foreground')}>
          <span aria-hidden="true" className={cn('flex size-6 items-center justify-center', n === step ? 'bg-primary text-primary-foreground' : 'bg-muted')}>
            {n < step ? <Check className="size-3.5" /> : n}
          </span>
          {t(n === 1 ? 'domains.step.address' : 'domains.step.dns')}
        </li>
      ))}
    </ol>
  )
}

/** Moves the site to another main address; shows what becomes of both before anything changes. */
function ChangeDomain({ site, onApply, onClose }: { site: Site; onApply: (rows: Row[]) => Promise<void>; onClose: () => void }) {
  const { t } = useI18n()
  const old = site.domains.find((d) => d.primary)
  const [value, setValue] = useState('')
  const [keep, setKeep] = useState(true)
  const [tried, setTried] = useState(false)
  const name = bareName(value)
  const wrong = !validName(name) ? t('domains.invalid') : name === old?.name || name === old?.display ? t('domains.exists', { domain: name }) : ''
  const change = useMutation({
    mutationFn: () => {
      const others = rowsOf(site).filter((r) => !r.primary && r.name !== name)
      const previous = keep && old ? [{ name: old.name, primary: false, redirect: true }] : []
      return onApply([{ name, primary: true, redirect: false }, ...previous, ...others])
    },
    onSuccess: onClose,
  })
  return (
    <form
      noValidate
      className="grid grid-cols-[minmax(0,1fr)] gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        setTried(true)
        if (!wrong) change.mutate()
      }}
    >
      <p className="text-muted-foreground text-sm">{t('domains.changeExplain', { domain: old?.display ?? '' })}</p>
      <Field
        id="new-primary"
        label={t('domains.newPrimary')}
        hint={t('new.domainHint')}
        error={tried ? wrong : ''}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        value={value}
        onChange={(e) => {
          setValue(e.target.value)
          setTried(false)
          change.reset()
        }}
        onBlur={() => name && setTried(true)}
      />
      <label className="flex cursor-pointer items-start gap-2 text-sm pointer-coarse:min-h-11 pointer-coarse:items-center">
        <input type="checkbox" className="accent-primary mt-0.5 size-5 shrink-0 pointer-coarse:mt-0" checked={keep} onChange={(e) => setKeep(e.target.checked)} />
        {t('domains.keepOld', { domain: old?.display ?? '' })}
      </label>
      {!wrong && (
        <dl aria-label={t('domains.after')} className="grid gap-3 border p-3 text-sm">
          {[
            [name, t('domains.role.primary')],
            [old?.display ?? '', keep ? t('domains.role.redirect') : t('domains.stops')],
          ].map(([address, role]) => (
            <div key={address} className="grid gap-0.5">
              <dt className="font-medium break-all">{address}</dt>
              <dd className="text-muted-foreground text-xs">{role}</dd>
            </div>
          ))}
        </dl>
      )}
      <ErrorAlert message={change.isError ? errorMessage(t, change.error) : ''} />
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={change.isPending}>
          {t('domains.change')}
        </Button>
        <Button type="button" variant="ghost" disabled={change.isPending} onClick={onClose}>
          {t('common.cancel')}
        </Button>
      </div>
    </form>
  )
}
