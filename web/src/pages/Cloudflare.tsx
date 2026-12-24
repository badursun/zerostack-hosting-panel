import { useMemo, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Plus, RefreshCw, ShieldCheck, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { ApiError } from '@/api/client'
import { cloudflareApi, useCloudflareAccounts } from '@/api/hooks'
import type { CloudflareAccount } from '@/api/types'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { cloudflareErrorText } from '@/lib/cloudflare'
import { formatDateTime } from '@/lib/format'
import { StackableSheet } from '@/components/sheets'
import { BrandIcon } from '@/ui/brand-icon'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert, Field, SecretField } from '@/ui/form'
import { GuideLink } from '@/ui/guide-link'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { Steps } from '@/ui/steps'
import { TokenCheck, TokenGuide, clearTokenGuideProgress } from './CloudflareToken'
import { SettingsCard } from './SettingsCard'
import { SavedWithOtherKeyMark } from './KeyBackup'

const DAY_MS = 86_400_000
const EXPIRY_WARNING_MS = 14 * DAY_MS

/**
 * Shows an expired token in red and warns during the last 14 days. The parameter-free
 * Cloudflare tokens are the common case, so this only uses the expiry the API reported.
 */
function expiryBadge(expires: number | undefined, now: number): { kind: 'bad' | 'warn'; key: MessageKey; count?: number } | null {
  if (typeof expires !== 'number') return null
  const left = expires - now
  if (left <= 0) return { kind: 'bad', key: 'cloudflare.tokenExpired' }
  if (left < EXPIRY_WARNING_MS) return { kind: 'warn', key: 'cloudflare.tokenExpiring', count: Math.max(1, Math.ceil(left / DAY_MS)) }
  return null
}

export function Cloudflare() {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const accounts = useCloudflareAccounts()
  const [adding, setAdding] = useState(false)
  const [connected, setConnected] = useState<string | null>(null) // just added, its check is next
  const [checking, setChecking] = useState<CloudflareAccount | null>(null)
  const [filter, setFilter] = useState('')
  const [removing, setRemoving] = useState<CloudflareAccount | null>(null)
  const [now] = useState(() => Date.now())
  const labelOf = (account: CloudflareAccount) => account.label || t('cloudflare.unnamed')
  const showFilter = (accounts.data?.length ?? 0) > 5
  const list = useMemo(() => {
    const all = accounts.data ?? []
    const q = all.length > 5 ? filter.trim().toLowerCase() : ''
    return q ? all.filter((a) => a.label.toLowerCase().includes(q) || a.token_hint.toLowerCase().includes(q)) : all
  }, [accounts.data, filter])
  return (
    <SettingsCard
      title={t('settings.nav.cloudflare')}
      description={t('cloudflare.accountsHint')}
      action={
        <Button type="button" className="w-fit max-sm:w-full" onClick={() => {
            setConnected(null)
            setAdding(true)
          }}>
          <Plus aria-hidden="true" />
          {t('cloudflare.addAccount')}
        </Button>
      }
    >
      {accounts.isError && (
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
          <ErrorAlert message={cloudflareErrorText(t, accounts.error)} />
          <Button variant="outline" size="sm" className="w-fit" onClick={() => void accounts.refetch()}>
            {t('common.retry')}
          </Button>
        </div>
      )}
      {accounts.isPending && (
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
          <Skeleton className="h-12 w-full" />
          <Skeleton className="h-12 w-full" />
        </div>
      )}
      {accounts.isSuccess && accounts.data.length === 0 && <p className="text-muted-foreground text-sm">{t('cloudflare.empty')}</p>}
      {accounts.isSuccess && accounts.data.length > 0 && (
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
          {showFilter && (
            <div className="grid gap-1 sm:max-w-xs">
              <Label htmlFor="cloudflare-filter" className="text-muted-foreground text-xs">
                {t('cloudflare.filter')}
              </Label>
              <Input
                id="cloudflare-filter"
                type="search"
                placeholder={t('cloudflare.filterPlaceholder')}
                value={filter}
                onChange={(e) => setFilter(e.target.value)}
              />
            </div>
          )}
          {list.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t('cloudflare.noMatches')}</p>
          ) : (
            <ul aria-label={t('settings.nav.cloudflare')} className="max-h-80 min-w-0 divide-y overflow-y-auto overscroll-contain border-y">
              {list.map((a) => {
                const expiry = expiryBadge(a.token_expires_on, now)
                return (
                  <li key={a.id} className="flex min-w-0 flex-wrap items-center gap-3 py-3 text-sm">
                    <BrandIcon name="cloudflare" className="mt-0.5 self-start" />
                    <span className="grid min-w-0 flex-1 gap-0.5">
                      <span className="flex min-w-0 max-w-full flex-wrap items-center gap-2">
                        <span className="min-w-0 max-w-full font-medium break-words [overflow-wrap:anywhere]">{labelOf(a)}</span>
                        <SavedWithOtherKeyMark name={`cloudflare.token.${a.id}`} />
                        {expiry && (
                          <Status kind={expiry.kind} className="h-auto min-h-6 max-w-full py-0.5 text-start whitespace-normal">
                            {t(expiry.key, expiry.count === undefined ? undefined : { count: expiry.count })}
                          </Status>
                        )}
                      </span>
                      <span className="text-muted-foreground min-w-0 max-w-full font-mono text-xs break-all">{a.token_hint}</span>
                      <span className="text-muted-foreground min-w-0 max-w-full text-xs break-words [overflow-wrap:anywhere]">
                        {t('cloudflare.created', { date: formatDateTime(lang, a.created_at) })}
                        {typeof a.token_expires_on === 'number' &&
                          ` · ${t('cloudflare.expires', { date: formatDateTime(lang, a.token_expires_on) })}`}
                      </span>
                    </span>
                    <Button variant="outline" size="sm" aria-label={t('cloudflare.check.label', { label: labelOf(a) })} onClick={() => setChecking(a)}>
                      <ShieldCheck aria-hidden="true" />
                      {t('cloudflare.check.run')}
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label={t('cloudflare.removeLabel', { label: labelOf(a) })}
                      onClick={() => setRemoving(a)}
                    >
                      <Trash2 aria-hidden="true" />
                    </Button>
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      )}
      <StackableSheet open={adding} onOpenChange={setAdding} title={t('cloudflare.addTitle')} size="md">
        {adding && (
          <div className="grid gap-5">
            <Steps step={connected ? 2 : 1} labels={[t('cloudflare.token'), t('cloudflare.check.title')]} />
            {connected ? <TokenCheck accountId={connected} onClose={() => setAdding(false)} /> : <AddAccountForm onClose={() => setAdding(false)} onConnected={setConnected} />}
          </div>
        )}
      </StackableSheet>
      <StackableSheet open={!!checking} onOpenChange={(o) => !o && setChecking(null)} title={t('cloudflare.check.title')} subtitle={checking ? labelOf(checking) : undefined} size="md">
        {checking && <TokenCheck accountId={checking.id} onClose={() => setChecking(null)} />}
      </StackableSheet>
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(null)}
        title={t('cloudflare.remove')}
        confirmLabel={t('cloudflare.remove')}
        destructive
        requireText={removing ? removing.label || removing.token_hint : ''}
        description={<p>{t('cloudflare.removeExplain')}</p>}
        onConfirm={async () => {
          await cloudflareApi.remove(removing?.id ?? '')
          await qc.invalidateQueries({ queryKey: ['cloudflare'] })
          toast(t('cloudflare.removed'))
        }}
      />
    </SettingsCard>
  )
}

function tokenProblem(value: string): MessageKey | '' {
  const token = value.trim()
  if (!token) return 'cloudflare.tokenRequired'
  if (/\s/.test(token)) return 'cloudflare.tokenSpaces'
  if (token.length > 500) return 'cloudflare.tokenLong'
  return ''
}

function labelProblem(value: string): MessageKey | '' {
  const label = value.trim()
  if (/[\r\n]/.test(label)) return 'cloudflare.labelNewline'
  if (label.length > 100) return 'cloudflare.labelLong'
  return ''
}

function AddAccountForm({ onClose, onConnected }: { onClose: () => void; onConnected: (id: string) => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const [token, setToken] = useState('')
  const [label, setLabel] = useState('')
  const [touched, setTouched] = useState({ token: false, label: false })
  const [tried, setTried] = useState(false)
  const tokenKey = tokenProblem(token)
  const labelKey = labelProblem(label)
  const add = useMutation({
    mutationFn: (value: string) => cloudflareApi.add({ token: value.trim(), label: label.trim() }),
    onSuccess: (account) => {
      clearTokenGuideProgress()
      toast(t('cloudflare.connected'))
      void qc.invalidateQueries({ queryKey: ['cloudflare'] })
      onConnected(account.id)
    },
  })
  const serverToken = add.isError && add.error instanceof ApiError && add.error.code.startsWith('cloudflare.token_') ? cloudflareErrorText(t, add.error) : ''
  const serverLabel = add.isError && add.error instanceof ApiError && add.error.code === 'cloudflare.label_invalid' ? cloudflareErrorText(t, add.error) : ''
  const generalError = add.isError && !serverToken && !serverLabel ? cloudflareErrorText(t, add.error) : ''
  const tokenError = (touched.token || tried ? (tokenKey ? t(tokenKey) : '') : '') || serverToken
  const labelError = (touched.label || tried ? (labelKey ? t(labelKey) : '') : '') || serverLabel
  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        setTried(true)
        if (tokenKey || labelKey) return
        add.mutate(token)
      }}
    >
      <ErrorAlert message={generalError} />
      <div className="flex justify-end">
        <GuideLink guide="cloudflare-token" />
      </div>
      <TokenGuide />
      <h3 className="border-t pt-4 text-sm font-medium">{t('cloudflare.step.paste')}</h3>
      <SecretField
        id="cloudflare-token"
        autoComplete="off"
        label={t('cloudflare.token')}
        hint={t('cloudflare.tokenHint')}
        error={tokenError}
        value={token}
        disabled={add.isPending}
        onBlur={() => setTouched((v) => ({ ...v, token: true }))}
        onPaste={(e) => {
          // A pasted token is complete: connect at once.
          const pasted = e.clipboardData.getData('text').trim()
          if (tokenProblem(pasted) || labelKey || add.isPending) return
          e.preventDefault()
          setToken(pasted)
          add.mutate(pasted)
        }}
        onChange={(e) => {
          setToken(e.target.value)
          if (add.isError) add.reset()
        }}
      />
      <Field
        id="cloudflare-label"
        label={t('cloudflare.label')}
        hint={t('cloudflare.labelHint')}
        error={labelError}
        value={label}
        disabled={add.isPending}
        onBlur={() => setTouched((v) => ({ ...v, label: true }))}
        onChange={(e) => {
          setLabel(e.target.value)
          if (add.isError) add.reset()
        }}
      />
      <div className="flex flex-wrap justify-end gap-2">
        <Button type="button" variant="ghost" disabled={add.isPending} onClick={onClose}>
          {t('common.cancel')}
        </Button>
        <Button type="submit" disabled={add.isPending} aria-busy={add.isPending || undefined}>
          {add.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
          {add.isPending ? t('cloudflare.connecting') : t('cloudflare.connect')}
        </Button>
      </div>
    </form>
  )
}
