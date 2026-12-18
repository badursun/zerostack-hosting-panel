import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, ExternalLink, Lock, LockOpen, MoreHorizontal, Pencil, Plus, RefreshCw, RotateCw, Star, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { StackableSheet } from '@/components/sheets'
import { keys, siteApi, useCloudflareSite, useSystem } from '@/api/hooks'
import type { Domain, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { formatDateTime, formatTimestampDate } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { Copyable } from '@/ui/copyable'
import { ErrorAlert, Field, Section } from '@/ui/form'
import { Select } from '@/ui/select'
import { DomainBadge, domainDetail } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { useRefreshSite } from './common'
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
  const [changing, setChanging] = useState(false)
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
          <Button variant="outline" size="sm" disabled={check.isPending} onClick={() => check.mutate()}>
            <RefreshCw aria-hidden="true" className={check.isPending ? 'animate-spin' : ''} />
            {t('domains.checkNow')}
          </Button>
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
              {(d.dns_state === 'nxdomain' || d.dns_state === 'mismatch') && <DnsRecords domain={d} ips={system.data?.public_ips ?? []} />}
            </li>
          ))}
        </ul>
        {checkedAt > 0 && <p className="text-muted-foreground text-xs">{t('domains.checkedAt', { time: formatDateTime(lang, checkedAt) })}</p>}
        {system.data && !managed && <p className="text-muted-foreground text-xs">{t('domains.noProxy')}</p>}
      </Section>

      <AddDomain site={site} onAdd={(row) => apply([...rowsOf(site), row])} />

      <ChangeDialog site={site} open={changing} onOpenChange={setChanging} onApply={apply} />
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
      {cloudflare.isError && (
        <Section title={t('settings.nav.cloudflare')}>
          <ErrorAlert message={cloudflareErrorText(t, cloudflare.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void cloudflare.refetch()}>
            {t('common.retry')}
          </Button>
        </Section>
      )}
      {cloudflare.data?.configured && <CloudflareSitePanel siteId={site.id} status={cloudflare.data} />}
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

function DnsRecords({ domain, ips }: { domain: Pick<Domain, 'name' | 'display'>; ips: string[] }) {
  const { t } = useI18n()
  if (ips.length === 0) return <p className="text-muted-foreground text-xs">{t('domains.dnsNoIp')}</p>
  return (
    <div className="grid gap-2">
      <p className="text-xs">{t('domains.dnsHow')}</p>
      {ips.map((ip) => (
        <Copyable key={ip} label={t('domains.dnsRecord', { type: ip.includes(':') ? 'AAAA' : 'A', name: domain.display })} value={ip} />
      ))}
    </div>
  )
}

function AddDomain({ site, onAdd }: { site: Site; onAdd: (row: Row) => Promise<void> }) {
  const { t } = useI18n()
  const primary = site.domains.find((d) => d.primary)
  const base = (primary?.name ?? '').replace(/^www\./, '')
  const [kind, setKind] = useState<'sub' | 'other'>('sub')
  const [value, setValue] = useState('')
  const [redirect, setRedirect] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function submit(e: React.FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const v = value.trim()
      await onAdd({ name: kind === 'sub' ? `${v}.${base}` : v, primary: false, redirect })
      setValue('')
    } catch (err) {
      setError(errorMessage(t, err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Section title={t('domains.add')}>
      <form className="grid grid-cols-[minmax(0,1fr)] gap-4 rounded-xl border p-4" onSubmit={(e) => void submit(e)}>
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="grid content-start gap-1.5">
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
          <div className="grid content-start gap-1.5">
            <Label htmlFor="domain-name">{kind === 'sub' ? t('domains.kind.sub') : t('new.domain')}</Label>
            <Input
              id="domain-name"
              required
              value={value}
              placeholder={kind === 'sub' ? 'www' : 'example.com'}
              autoCapitalize="none"
              spellCheck={false}
              onChange={(e) => setValue(e.target.value)}
            />
            {kind === 'sub' && (
              <p className="text-muted-foreground text-xs break-all">
                {value.trim() || 'www'}.{base}
              </p>
            )}
          </div>
        </div>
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
        <ErrorAlert message={error} />
        <Button type="submit" className="w-fit" disabled={busy || !value.trim()}>
          <Plus aria-hidden="true" />
          {t('common.add')}
        </Button>
      </form>
    </Section>
  )
}

/** Moves the site to another main address; the old one can keep redirecting to it. */
function ChangeDialog({ site, open, onOpenChange, onApply }: { site: Site; open: boolean; onOpenChange: (o: boolean) => void; onApply: (rows: Row[]) => Promise<void> }) {
  const { t } = useI18n()
  const old = site.domains.find((d) => d.primary)
  const [name, setName] = useState('')
  const [keep, setKeep] = useState(true)
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('domains.change')}
      confirmLabel={t('domains.change')}
      description={<p>{t('domains.changeExplain', { domain: old?.display ?? '' })}</p>}
      onConfirm={async () => {
        const next = name.trim().toLowerCase()
        const others = rowsOf(site).filter((r) => !r.primary && r.name !== next)
        const previous = keep && old && old.name !== next ? [{ name: old.name, primary: false, redirect: true }] : []
        await onApply([{ name: next, primary: true, redirect: false }, ...previous, ...others])
        setName('')
      }}
    >
      <div className="grid gap-3">
        <Field
          id="new-primary"
          label={t('domains.newPrimary')}
          hint={t('new.domainHint')}
          required
          autoCapitalize="none"
          spellCheck={false}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <label className="flex cursor-pointer items-start gap-2 text-sm pointer-coarse:min-h-11 pointer-coarse:items-center">
          <input type="checkbox" className="accent-primary mt-0.5 size-5 shrink-0 pointer-coarse:mt-0" checked={keep} onChange={(e) => setKeep(e.target.checked)} />
          {t('domains.keepOld', { domain: old?.display ?? '' })}
        </label>
      </div>
    </ConfirmDialog>
  )
}
