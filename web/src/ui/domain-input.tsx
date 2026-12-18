import { useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Search } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { cloudflareApi, keys, useCloudflareAccounts } from '@/api/hooks'
import { useI18n } from '@/i18n/provider'
import { accountProblemText, cloudflareErrorText } from '@/lib/cloudflare'
import { bareDomain, validDomain } from '@/lib/domain'
import { BrandIcon } from './brand-icon'
import { ErrorAlert } from './form'

type Props = {
  id: string
  label: string
  hint?: string
  error?: string
  value: string
  disabled?: boolean
  onChange: (value: string) => void
  /** The field was left or a domain was chosen: what is in it can be judged now. */
  onSettled?: () => void
}

/** A whole domain: "https://" stands before it, a pasted link is reduced to its domain, and with a
 * connected Cloudflare account it can be chosen from a list. */
export function DomainInput({ id, label, hint, error, value, disabled, onChange, onSettled }: Props) {
  const { t } = useI18n()
  const input = useRef<HTMLInputElement>(null)
  const accounts = useCloudflareAccounts()
  const [choosing, setChoosing] = useState(false)
  const described = [hint && `${id}-hint`, error && `${id}-error`].filter(Boolean).join(' ') || undefined
  return (
    <div className="grid gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <div className="flex">
        <span aria-hidden="true" className="bg-muted text-muted-foreground flex items-center border border-e-0 px-2.5 text-sm select-none">
          {'https://'}
        </span>
        <Input
          ref={input}
          id={id}
          className="min-w-0 flex-1"
          inputMode="url"
          autoCapitalize="none"
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          placeholder={'example.com'}
          aria-describedby={described}
          aria-invalid={!!error || undefined}
          value={value}
          disabled={disabled}
          onChange={(e) => onChange(e.target.value)}
          onBlur={() => {
            if (!value.trim()) return
            onChange(bareDomain(value))
            onSettled?.()
          }}
        />
        {!!accounts.data?.length && (
          <Button type="button" variant="outline" size="icon" className="pointer-coarse:size-11 shrink-0 border-s-0" disabled={disabled} aria-label={t('zones.open')} title={t('zones.open')} onClick={() => setChoosing(true)}>
            <BrandIcon name="cloudflare" className="size-5" />
          </Button>
        )}
      </div>
      {hint && (
        <p id={`${id}-hint`} className="text-muted-foreground text-xs">
          {hint}
        </p>
      )}
      {error && (
        <p id={`${id}-error`} className="text-destructive text-xs break-words">
          {error}
        </p>
      )}
      <StackableSheet open={choosing} onOpenChange={setChoosing} title={t('zones.title')} size="md">
        {choosing && (
          <Zones
            onChoose={(name) => {
              onChange(name)
              onSettled?.()
              setChoosing(false)
            }}
          />
        )}
      </StackableSheet>
    </div>
  )
}

const shown = 50

/** The domains of the connected accounts that no site uses yet. */
function Zones({ onChoose }: { onChoose: (name: string) => void }) {
  const { t } = useI18n()
  const [q, setQ] = useState('')
  const zones = useQuery({ queryKey: keys.cloudflareZones, queryFn: cloudflareApi.zones })
  const needle = bareDomain(q)
  const found = (zones.data?.zones ?? []).filter((z) => z.name.includes(needle))
  if (zones.isPending)
    return (
      <div className="grid gap-3" aria-busy="true">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-11 w-full" />
        ))}
      </div>
    )
  if (zones.isError)
    return (
      <div className="grid gap-3">
        <ErrorAlert message={cloudflareErrorText(t, zones.error)} />
        <Button variant="outline" className="w-fit" onClick={() => void zones.refetch()}>
          {t('common.retry')}
        </Button>
      </div>
    )
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      <p className="text-muted-foreground text-sm">{t('zones.hint')}</p>
      {zones.data.account_problems.map((p) => (
        <p key={p.account_id} className="text-xs font-medium break-words text-[var(--status-warn-fg)]">
          {accountProblemText(t, p)}
        </p>
      ))}
      {zones.data.zones.length > 0 && (
        <div className="relative">
          <Search aria-hidden="true" className="text-muted-foreground absolute start-2.5 top-1/2 size-4 -translate-y-1/2" />
          <Input type="search" className="ps-8" aria-label={t('zones.search')} placeholder={t('zones.search')} autoCapitalize="none" spellCheck={false} value={q} onChange={(e) => setQ(e.target.value)} />
        </div>
      )}
      {found.length === 0 ? (
        <p className="text-muted-foreground text-sm">{t(zones.data.zones.length ? 'zones.noMatches' : 'zones.none')}</p>
      ) : (
        <ul aria-label={t('zones.title')} className="divide-y border">
          {found.slice(0, shown).map((z) => (
            <li key={z.name}>
              <button type="button" onClick={() => onChoose(z.name)} className="hover:bg-accent/60 focus-visible:bg-accent flex min-h-11 w-full flex-wrap items-center justify-between gap-x-3 px-3 py-2 text-start text-sm outline-none">
                <span className="min-w-0 font-medium break-all">{z.name}</span>
                <span className="text-muted-foreground text-xs">{[z.account_label, z.status && z.status !== 'active' && t('zones.inactive')].filter(Boolean).join(' · ')}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {found.length > shown && <p className="text-muted-foreground text-xs">{t('zones.more', { count: found.length - shown })}</p>}
      {zones.data.in_use > 0 && <p className="text-muted-foreground text-xs">{t('zones.inUse', { count: zones.data.in_use })}</p>}
    </div>
  )
}

/** What is wrong with a domain, if anything: its spelling, or that a site has it already. */
export function domainProblem(t: ReturnType<typeof useI18n>['t'], name: string, sites: { name: string; domains: { name: string; display: string }[] }[]): string {
  if (!validDomain(name)) return t('domains.invalid')
  const owner = sites.find((s) => s.domains.some((d) => d.name === name || d.display === name))
  return owner ? t('domains.taken', { domain: name, site: owner.name }) : ''
}
