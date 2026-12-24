import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, RefreshCw, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { errorMessage } from '@/i18n/errors'
import type { MessageKey } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { ErrorAlert, Field, Row, SecretField } from '@/ui/form'
import { Select } from '@/ui/select'
import { Status } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { SavedWithOtherKeyMark } from './KeyBackup'
import { SettingsCard } from './SettingsCard'

type Kind = 'anthropic' | 'openai' | 'opencode'
const kinds: Kind[] = ['anthropic', 'openai', 'opencode']
type Wire = 'messages' | 'responses' | 'chat'

type Price = {
  input: number
  output: number
  cache_read: number
  cache_write: number
  date: string
}
export type AgentProvider = {
  id: string
  kind: Kind
  name: string
  key_hint: string
  state: string; // unchecked | ok | a provider error code
  checked_at: number
  limits: { tokens_per_day: number; usd_per_day: number }
  prices: Record<string, Price>
  wires: Record<string, Wire>
  created_at: number
}
export type AgentModel = {
  id: string
  name: string
  context: number
  max_output: number
  tools: boolean
  reasoning: boolean
  images: boolean
  wire: Wire
  price:
    | (Omit<Price, 'date'> & { source: 'api' | 'table' | 'user'; date: string })
    | null
}
type Quota =
  | { provided: false }
  | {
      provided: true
      meters: {
        name: string
        status: string
        percent: number
        resets_at: number
      }[]
    }

const enc = encodeURIComponent
export const agentProviderApi = {
  list: () =>
    api<{ providers: AgentProvider[] }>('GET', '/api/agent/providers').then(
      (r) => r.providers,
    ),
  add: (body: { kind: Kind; name: string; key: string }) =>
    api<AgentProvider>('POST', '/api/agent/providers', body),
  patch: (
    id: string,
    body: Partial<{
      name: string
      key: string
      limits: AgentProvider['limits']
      prices: AgentProvider['prices']
      wires: AgentProvider['wires']
    }>,
  ) => api<AgentProvider>('PATCH', `/api/agent/providers/${enc(id)}`, body),
  remove: (id: string) =>
    api<void>('DELETE', `/api/agent/providers/${enc(id)}`),
  check: (id: string) =>
    api<{ state: string; checked_at: number }>(
      'POST',
      `/api/agent/providers/${enc(id)}/check`,
    ),
  models: (id: string, fresh = false) =>
    api<{ models: AgentModel[]; listed_at: number }>(
      'GET',
      `/api/agent/providers/${enc(id)}/models${fresh ? '?fresh=1' : ''}`,
    ),
  quota: (id: string) =>
    api<Quota>('GET', `/api/agent/providers/${enc(id)}/quota`),
}
const listKey = ['agent', 'providers'] as const

/** Puts a connection test's answer into the list at once (the list may still hold the state of
 * before the test). */
function applyCheck(qc: ReturnType<typeof useQueryClient>, id: string, r: { state: string; checked_at: number }) {
  qc.setQueryData<AgentProvider[]>(listKey, (list) => list?.map((p) => (p.id === id ? { ...p, state: r.state, checked_at: r.checked_at } : p)))
}

export function useAgentProviders() {
  return useQuery({ queryKey: listKey, queryFn: agentProviderApi.list })
}

function stateKey(state: string): MessageKey {
  const known = [
    'unchecked',
    'ok',
    'key_refused',
    'no_credit',
    'rate_limited',
    'overloaded',
    'network',
  ]
  return `agentProviders.state.${known.includes(state) ? state : 'failed'}` as MessageKey
}

function StateBadge({ state }: { state: string }) {
  const { t } = useI18n()
  const kind = state === 'ok' ? 'ok' : state === 'unchecked' ? 'muted' : 'bad'
  return <Status kind={kind}>{t(stateKey(state))}</Status>
}

/** Settings → AI: the vendors the site agent may use, with the user's own keys (ADR-0028). */
export function AgentProviders() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const providers = useAgentProviders()
  const [adding, setAdding] = useState(false)
  const [open, setOpen] = useState<string | null>(null)
  const [removing, setRemoving] = useState<AgentProvider | null>(null)
  const current = providers.data?.find((p) => p.id === open) ?? null
  return (
    <SettingsCard
      title={t('agentProviders.title')}
      description={t('agentProviders.hint')}
      action={
        <Button
          type="button"
          className="w-fit max-sm:w-full"
          onClick={() => setAdding(true)}
        >
          <Plus aria-hidden="true" />
          {t('agentProviders.add')}
        </Button>
      }
    >
      {providers.isPending && <Skeleton className="h-12 w-full" />}
      {providers.isError && (
        <ErrorAlert message={errorMessage(t, providers.error)} />
      )}
      {providers.isSuccess && providers.data.length === 0 && (
        <p className="text-muted-foreground text-sm">
          {t('agentProviders.empty')}
        </p>
      )}
      {providers.isSuccess && providers.data.length > 0 && (
        <ul
          aria-label={t('agentProviders.title')}
          className="min-w-0 divide-y border-y"
        >
          {providers.data.map((p) => (
            <li
              key={p.id}
              className="flex min-w-0 flex-wrap items-center gap-3 py-3 text-sm"
            >
              <span className="grid min-w-0 flex-1 gap-0.5">
                <span className="flex min-w-0 flex-wrap items-center gap-2">
                  <span className="font-medium break-words [overflow-wrap:anywhere]">
                    {p.name}
                  </span>
                  <StateBadge state={p.state} />
                  <SavedWithOtherKeyMark name={`agent.provider.${p.id}.key`} />
                </span>
                <span className="text-muted-foreground text-xs">
                  {t(`agentProviders.kind.${p.kind}`)} ·{' '}
                  <span className="font-mono">{p.key_hint}</span>
                </span>
              </span>
              <Button
                variant="outline"
                size="sm"
                aria-label={t('agentProviders.openLabel', { name: p.name })}
                onClick={() => setOpen(p.id)}
              >
                {t('agentProviders.open')}
              </Button>
              <Button
                variant="ghost"
                size="icon"
                aria-label={t('agentProviders.removeLabel', { name: p.name })}
                onClick={() => setRemoving(p)}
              >
                <Trash2 aria-hidden="true" />
              </Button>
            </li>
          ))}
        </ul>
      )}
      <StackableSheet
        open={adding}
        onOpenChange={setAdding}
        title={t('agentProviders.add')}
        size="md"
      >
        {adding && (
          <AddProvider
            onAdded={(id) => {
              setAdding(false)
              setOpen(id)
            }}
          />
        )}
      </StackableSheet>
      <StackableSheet
        open={!!current}
        onOpenChange={(o) => !o && setOpen(null)}
        title={current?.name ?? ''}
        subtitle={
          current ? t(`agentProviders.kind.${current.kind}`) : undefined
        }
        size="lg"
      >
        {current && <ProviderDetails provider={current} />}
      </StackableSheet>
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(null)}
        title={t('agentProviders.remove')}
        confirmLabel={t('agentProviders.remove')}
        destructive
        description={<p>{t('agentProviders.removeExplain')}</p>}
        onConfirm={async () => {
          await agentProviderApi.remove(removing?.id ?? '')
          await qc.invalidateQueries({ queryKey: listKey })
          toast(t('agentProviders.removed'))
        }}
      />
    </SettingsCard>
  )
}

function AddProvider({ onAdded }: { onAdded: (id: string) => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const [kind, setKind] = useState<Kind>('anthropic')
  const [name, setName] = useState('')
  const [key, setKey] = useState('')
  const add = useMutation({
    mutationFn: async () => {
      const p = await agentProviderApi.add({
        kind,
        name: name.trim() || t(`agentProviders.kind.${kind}`),
        key: key.trim(),
      })
      // Test the new key at once; the answer shows in the provider's sheet.
      const checked = await agentProviderApi.check(p.id).catch(() => undefined)
      return { p, checked }
    },
    onSuccess: async ({ p, checked }) => {
      await qc.invalidateQueries({ queryKey: listKey })
      if (checked) applyCheck(qc, p.id, checked)
      toast(t('agentProviders.added'))
      onAdded(p.id)
    },
  })
  return (
    <form
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (key.trim()) add.mutate()
      }}
    >
      <div className="grid gap-1.5">
        <label htmlFor="agent-provider-kind" className="text-sm font-medium">
          {t('agentProviders.kindLabel')}
        </label>
        <Select
          id="agent-provider-kind"
          value={kind}
          onChange={(v) => setKind(v as Kind)}
          options={kinds.map((k) => ({
            value: k,
            label: t(`agentProviders.kind.${k}`),
          }))}
        />
      </div>
      <Field
        id="agent-provider-name"
        label={t('agentProviders.name')}
        value={name}
        placeholder={t(`agentProviders.kind.${kind}`)}
        maxLength={60}
        onChange={(e) => setName(e.target.value)}
      />
      <SecretField
        id="agent-provider-key"
        label={t('agentProviders.key')}
        value={key}
        autoComplete="off"
        hint={t(`agentProviders.keyHint.${kind}`)}
        onChange={(e) => setKey(e.target.value)}
      />
      <ErrorAlert message={add.isError ? errorMessage(t, add.error) : ''} />
      <Button
        type="submit"
        className="w-fit"
        disabled={!key.trim() || add.isPending}
      >
        {add.isPending ? t('agentProviders.testing') : t('agentProviders.save')}
      </Button>
    </form>
  )
}

function ProviderDetails({ provider }: { provider: AgentProvider }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const check = useMutation({
    mutationFn: () => agentProviderApi.check(provider.id),
    onSuccess: (r) => {
      applyCheck(qc, provider.id, r)
      void qc.invalidateQueries({ queryKey: ['agent', 'models', provider.id] })
      void qc.invalidateQueries({ queryKey: ['agent', 'quota', provider.id] })
    },
  })
  return (
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-6">
      <section className="grid gap-3">
        <div className="flex flex-wrap items-center gap-3">
          <StateBadge state={provider.state} />
          {provider.checked_at > 0 && (
            <span className="text-muted-foreground text-xs">
              {t('agentProviders.checkedAt', {
                date: formatDateTime(lang, provider.checked_at),
              })}
            </span>
          )}
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={check.isPending}
            onClick={() => check.mutate()}
          >
            <RefreshCw
              aria-hidden="true"
              className={
                check.isPending
                  ? 'animate-spin motion-reduce:animate-none'
                  : undefined
              }
            />
            {check.isPending
              ? t('agentProviders.testing')
              : t('agentProviders.test')}
          </Button>
        </div>
        <ErrorAlert
          message={check.isError ? errorMessage(t, check.error) : ''}
        />
      </section>
      {provider.state === 'ok' && (
        <>
          <QuotaSection provider={provider} />
          <ModelsSection provider={provider} />
        </>
      )}
      <LimitsSection provider={provider} />
      <KeySection provider={provider} />
    </div>
  )
}

function QuotaSection({ provider }: { provider: AgentProvider }) {
  const { t, lang } = useI18n()
  const quota = useQuery({
    queryKey: ['agent', 'quota', provider.id],
    queryFn: () => agentProviderApi.quota(provider.id),
  })
  const vendor = t(`agentProviders.kind.${provider.kind}`)
  return (
    <section className="grid gap-2" aria-label={t('agentProviders.quota')}>
      <h3 className="text-sm font-medium">{t('agentProviders.quota')}</h3>
      {quota.isPending && <Skeleton className="h-5 w-48" />}
      {quota.isError && <ErrorAlert message={errorMessage(t, quota.error)} />}
      {quota.data && !quota.data.provided && (
        <p className="text-muted-foreground text-sm">
          {t('agentProviders.quotaNone', { vendor })}
        </p>
      )}
      {quota.data?.provided &&
        quota.data.meters.map((m) => (
          <Row
            key={m.name}
            label={t(`agentProviders.meter.${m.name}` as MessageKey)}
          >
            {m.status === 'rate-limited' ? (
              <Status kind="bad">{t('agentProviders.meterLimited')}</Status>
            ) : null}{' '}
            {t('agentProviders.meterLine', {
              percent: Math.round(m.percent),
              date: formatDateTime(lang, m.resets_at),
            })}
          </Row>
        ))}
    </section>
  )
}

function tokens(lang: string, n: number) {
  return new Intl.NumberFormat(lang).format(n)
}

function money(lang: string, n: number) {
  return new Intl.NumberFormat(lang, {
    style: 'currency',
    currency: 'USD',
    maximumFractionDigits: 4,
  }).format(n)
}

function ModelsSection({ provider }: { provider: AgentProvider }) {
  const { t, lang } = useI18n()
  const models = useQuery({
    queryKey: ['agent', 'models', provider.id],
    queryFn: () => agentProviderApi.models(provider.id),
  })
  const [pricing, setPricing] = useState<AgentModel | null>(null)
  const vendor = t(`agentProviders.kind.${provider.kind}`)
  const unknown = t('agentProviders.unknown')
  return (
    <section className="grid min-w-0 gap-2">
      <h3 className="text-sm font-medium">{t('agentProviders.models')}</h3>
      <p className="text-muted-foreground text-xs">
        {t('agentProviders.modelsHint')}
      </p>
      {models.isPending && <Skeleton className="h-24 w-full" />}
      {models.isError && <ErrorAlert message={errorMessage(t, models.error)} />}
      {models.data && (
        <ul
          aria-label={t('agentProviders.models')}
          className="max-h-96 min-w-0 divide-y overflow-y-auto overscroll-contain border-y"
        >
          {models.data.models.map((m) => (
            <li
              key={m.id}
              className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 py-2 text-sm"
            >
              <span className="grid min-w-0 flex-1 gap-0.5">
                <span className="font-medium break-words">{m.name}</span>
                <span className="text-muted-foreground text-xs">
                  {t('agentProviders.limits', {
                    context: m.context ? tokens(lang, m.context) : unknown,
                    output: m.max_output ? tokens(lang, m.max_output) : unknown,
                  })}
                  {!m.tools && ` · ${t('agentProviders.noTools')}`}
                </span>
                <span className="text-muted-foreground text-xs">
                  {m.price
                    ? `${t('agentProviders.price', { input: money(lang, m.price.input), output: money(lang, m.price.output) })} · ${
                        m.price.source === 'api'
                          ? t('agentProviders.priceSource.api', { vendor })
                          : m.price.source === 'user'
                            ? t('agentProviders.priceSource.user')
                            : t('agentProviders.priceSource.table', {
                                date: m.price.date,
                              })
                      }`
                    : t('agentProviders.noPrice')}
                </span>
              </span>
              {provider.kind === 'opencode' && (
                <WireSelect provider={provider} model={m} />
              )}
              {m.price?.source !== 'api' && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => setPricing(m)}
                >
                  {t('agentProviders.setPrice')}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      <StackableSheet
        open={!!pricing}
        onOpenChange={(o) => !o && setPricing(null)}
        title={
          pricing ? t('agentProviders.priceTitle', { model: pricing.name }) : ''
        }
        size="sm"
      >
        {pricing && (
          <PriceForm
            provider={provider}
            model={pricing}
            onDone={() => setPricing(null)}
          />
        )}
      </StackableSheet>
    </section>
  )
}

function WireSelect({
  provider,
  model,
}: {
  provider: AgentProvider
  model: AgentModel
}) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const save = useMutation({
    mutationFn: (wire: Wire) =>
      agentProviderApi.patch(provider.id, {
        wires: { ...provider.wires, [model.id]: wire },
      }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: listKey })
      void qc.invalidateQueries({ queryKey: ['agent', 'models', provider.id] })
    },
  })
  const wires: Wire[] = ['messages', 'responses', 'chat']
  return (
    <Select
      aria-label={t('agentProviders.wireLabel', { model: model.name })}
      className="w-40"
      value={model.wire}
      disabled={save.isPending}
      onChange={(v) => save.mutate(v as Wire)}
      options={wires.map((w) => ({
        value: w,
        label: t(`agentProviders.wire.${w}`),
      }))}
    />
  )
}

function PriceForm({
  provider,
  model,
  onDone,
}: {
  provider: AgentProvider
  model: AgentModel
  onDone: () => void
}) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const own = provider.prices[model.id]
  const start = own ??
    model.price ?? { input: 0, output: 0, cache_read: 0, cache_write: 0 }
  const [v, setV] = useState({
    input: String(start.input),
    output: String(start.output),
    cache_read: String(start.cache_read),
    cache_write: String(start.cache_write),
  })
  const num = (s: string) => Number(s.replace(',', '.'))
  const valid = Object.values(v).every(
    (s) => s.trim() !== '' && Number.isFinite(num(s)) && num(s) >= 0,
  )
  const save = useMutation({
    mutationFn: (prices: AgentProvider['prices']) =>
      agentProviderApi.patch(provider.id, { prices }),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: listKey })
      await qc.invalidateQueries({
        queryKey: ['agent', 'models', provider.id],
      })
      toast(t('agentProviders.saved'))
      onDone()
    },
  })
  const fields = ['input', 'output', 'cache_read', 'cache_write'] as const
  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (!valid) return
        const date = new Date().toISOString().slice(0, 10)
        save.mutate({
          ...provider.prices,
          [model.id]: {
            input: num(v.input),
            output: num(v.output),
            cache_read: num(v.cache_read),
            cache_write: num(v.cache_write),
            date,
          },
        })
      }}
    >
      <p className="text-muted-foreground text-sm">
        {t('agentProviders.priceHint')}
      </p>
      {fields.map((f) => (
        <Field
          key={f}
          id={`price-${f}`}
          label={t(`agentProviders.priceField.${f}`)}
          inputMode="decimal"
          value={v[f]}
          onChange={(e) => setV({ ...v, [f]: e.target.value })}
        />
      ))}
      <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={!valid || save.isPending}>
          {t('common.save')}
        </Button>
        {own && (
          <Button
            type="button"
            variant="outline"
            disabled={save.isPending}
            onClick={() => {
              const rest = { ...provider.prices }
              delete rest[model.id]
              save.mutate(rest)
            }}
          >
            {t('agentProviders.priceRemove')}
          </Button>
        )}
      </div>
    </form>
  )
}

function LimitsSection({ provider }: { provider: AgentProvider }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const [tokensPerDay, setTokens] = useState(
    provider.limits.tokens_per_day
      ? String(provider.limits.tokens_per_day)
      : '',
  )
  const [usdPerDay, setUSD] = useState(
    provider.limits.usd_per_day ? String(provider.limits.usd_per_day) : '',
  )
  const parse = (s: string) =>
    s.trim() === '' ? 0 : Number(s.replace(',', '.'))
  const valid = [tokensPerDay, usdPerDay].every(
    (s) => Number.isFinite(parse(s)) && parse(s) >= 0,
  )
  const save = useMutation({
    mutationFn: () =>
      agentProviderApi.patch(provider.id, {
        limits: {
          tokens_per_day: Math.floor(parse(tokensPerDay)),
          usd_per_day: parse(usdPerDay),
        },
      }),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: listKey })
      toast(t('agentProviders.saved'))
    },
  })
  return (
    <form
      className="grid gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) save.mutate()
      }}
    >
      <h3 className="text-sm font-medium">{t('agentProviders.limitsTitle')}</h3>
      <p className="text-muted-foreground text-xs">
        {t('agentProviders.limitsHint')}
      </p>
      <div className="grid items-start gap-3 sm:grid-cols-2">
        <Field
          id="limit-tokens"
          label={t('agentProviders.tokensPerDay')}
          inputMode="numeric"
          placeholder={t('agentProviders.noLimit')}
          value={tokensPerDay}
          onChange={(e) => setTokens(e.target.value)}
        />
        <Field
          id="limit-usd"
          label={t('agentProviders.usdPerDay')}
          inputMode="decimal"
          placeholder={t('agentProviders.noLimit')}
          hint={
            provider.kind === 'opencode'
              ? undefined
              : t('agentProviders.usdEstimated')
          }
          value={usdPerDay}
          onChange={(e) => setUSD(e.target.value)}
        />
      </div>
      <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
      <Button
        type="submit"
        variant="outline"
        className="w-fit"
        disabled={!valid || save.isPending}
      >
        {t('agentProviders.saveLimits')}
      </Button>
    </form>
  )
}

function KeySection({ provider }: { provider: AgentProvider }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  const [key, setKey] = useState('')
  const save = useMutation({
    mutationFn: async () => {
      await agentProviderApi.patch(provider.id, { key: key.trim() })
      return agentProviderApi.check(provider.id).catch(() => undefined)
    },
    onSuccess: async (checked) => {
      setKey('')
      await qc.invalidateQueries({ queryKey: listKey })
      if (checked) applyCheck(qc, provider.id, checked)
      await qc.invalidateQueries({
        queryKey: ['agent', 'models', provider.id],
      })
      toast(t('agentProviders.saved'))
    },
  })
  return (
    <form
      className="grid gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (key.trim()) save.mutate()
      }}
    >
      <SecretField
        id="agent-provider-new-key"
        label={t('agentProviders.replaceKey')}
        stored
        storedHint={provider.key_hint}
        value={key}
        autoComplete="off"
        onChange={(e) => setKey(e.target.value)}
      />
      <ErrorAlert message={save.isError ? errorMessage(t, save.error) : ''} />
      <Button
        type="submit"
        variant="outline"
        className="w-fit"
        disabled={!key.trim() || save.isPending}
      >
        {t('agentProviders.save')}
      </Button>
    </form>
  )
}
