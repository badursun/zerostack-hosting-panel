import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { MoreHorizontal, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { StackableSheet } from '@/components/sheets'
import { api } from '@/api/client'
import { mcpKeys, useMcpTokens, useSites } from '@/api/hooks'
import type { McpScope, McpToken, McpTokenCreated } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import { useI18n } from '@/i18n/provider'
import type { MessageKey } from '@/i18n/i18n'
import { formatDateTime, formatTimestampDate } from '@/lib/format'
import { ConfirmDialog } from '@/ui/confirm'
import { Copyable } from '@/ui/copyable'
import { ErrorAlert, Field } from '@/ui/form'
import { GuideLink } from '@/ui/guide-link'
import { Notice } from '@/ui/notice'
import { Select } from '@/ui/select'
import { StatusText } from '@/ui/status'
import { useToast } from '@/ui/toast'
import { McpConfirmations } from './McpConfirmations'
import { SettingsCard } from './SettingsCard'

export const SCOPES: McpScope[] = ['read', 'content', 'publish', 'lifecycle']
const presets = {
  read: ['read'],
  editor: ['read', 'content'],
  operator: ['read', 'content', 'publish', 'lifecycle'],
} as const satisfies Record<string, McpScope[]>
type Preset = keyof typeof presets | 'custom'
const EXPIRY = ['30', '90', '365', 'never'] as const

const scopeLabel = (s: McpScope) => `mcp.scope.${s}` as MessageKey

/** The command that adds this panel to Claude Code. */
export function claudeCommand(endpoint: string, secret: string) {
  return `claude mcp add --transport http zerostack ${endpoint} --header "Authorization: Bearer ${secret}"`
}

/** Settings → AI access (MCP): the administrator's tokens for MCP clients (ADR-0026 rules). */
export function McpTokens() {
  const { t, lang } = useI18n()
  const toast = useToast()
  const qc = useQueryClient()
  const tokens = useMcpTokens()
  const sites = useSites()
  const [adding, setAdding] = useState(false)
  const [revoking, setRevoking] = useState<McpToken | null>(null)
  const list = tokens.data?.tokens ?? []
  return (
    <>
      <SettingsCard
        title={t('mcp.title')}
        description={t('mcp.hint')}
        action={
          <Button onClick={() => setAdding(true)}>
            <Plus aria-hidden="true" />
            {t('mcp.connect')}
          </Button>
        }
      >
        <div className="grid min-w-0 gap-4">
          {tokens.isPending && <Skeleton className="h-14 w-full" />}
          {tokens.isError && <ErrorAlert message={errorMessage(t, tokens.error)} />}
          <McpConfirmations />
          {tokens.data && <Copyable label={t('mcp.endpoint')} value={tokens.data.endpoint} />}
          {tokens.data && list.length === 0 && <p className="text-muted-foreground text-sm">{t('mcp.empty')}</p>}
          {list.length > 0 && (
            <ul aria-label={t('mcp.list')} className="min-w-0 divide-y border-y">
              {list.map((tk) => (
                <li key={tk.id} className="flex min-w-0 items-start gap-3 py-3 text-sm">
                  <span className="grid min-w-0 flex-1 gap-1">
                    <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
                      <span className="font-medium break-words">{tk.name}</span>
                      {tk.state === 'expired' ? (
                        <StatusText kind="bad">{t('mcp.expired')}</StatusText>
                      ) : tk.expires_at === null ? (
                        <StatusText kind="warn">{t('mcp.neverExpires')}</StatusText>
                      ) : (
                        <span className="text-muted-foreground text-xs">{t('mcp.expires', { date: formatTimestampDate(lang, tk.expires_at) })}</span>
                      )}
                    </span>
                    <span className="text-muted-foreground text-xs break-words">
                      {tk.scopes.map((s) => t(scopeLabel(s))).join(', ')}
                      {' · '}
                      {tk.sites.length === 0 ? t('mcp.allSites') : siteNames(tk.sites, sites.data) ?? t('mcp.someSites', { count: tk.sites.length })}
                      {tk.confirm_publish && ` · ${t('mcp.confirmOn')}`}
                    </span>
                    <span className="text-muted-foreground text-xs">
                      {tk.last_used_at ? t('mcp.lastUsed', { time: formatDateTime(lang, tk.last_used_at) }) : t('mcp.neverUsed')}
                      <span className="font-mono"> · {tk.hint}</span>
                    </span>
                  </span>
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button variant="ghost" size="icon" className="pointer-fine:size-8 shrink-0" aria-label={t('mcp.actions', { name: tk.name })}>
                        <MoreHorizontal aria-hidden="true" />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuItem variant="destructive" onSelect={() => setRevoking(tk)}>
                        <Trash2 />
                        {t('mcp.revoke')}
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </li>
              ))}
            </ul>
          )}
        </div>
      </SettingsCard>
      <StackableSheet open={adding} onOpenChange={setAdding} title={t('mcp.connect')} size="md">
        {adding && <NewToken taken={list.map((tk) => tk.name)} onDone={() => setAdding(false)} />}
      </StackableSheet>
      <ConfirmDialog
        open={!!revoking}
        onOpenChange={(o) => !o && setRevoking(null)}
        title={t('mcp.revokeTitle')}
        confirmLabel={t('mcp.revoke')}
        destructive
        description={<p>{t('mcp.revokeExplain', { name: revoking?.name ?? '' })}</p>}
        onConfirm={async () => {
          await api('DELETE', `/api/mcp/tokens/${revoking?.id}`)
          await qc.invalidateQueries({ queryKey: mcpKeys.tokens })
          toast(t('mcp.revoked'))
        }}
      />
    </>
  )
}

/** A copy of the set with v added or taken out. */
type Ids = Set<string>
function toggle(set: Ids, v: string, on: boolean): Ids {
  const next = new Set(set)
  if (on) next.add(v)
  else next.delete(v)
  return next
}

/** The chosen sites by name when they are few, so the list says which ones. */
function siteNames(ids: string[], all: { id: string; name: string }[] | undefined): string | null {
  if (!all || ids.length > 3) return null
  const names = ids.map((id) => all.find((s) => s.id === id)?.name).filter(Boolean)
  return names.length === ids.length ? names.join(', ') : null
}

/** The client snippets for a new token: Claude Code, Claude Desktop and Cursor. */
export function clientSnippets(endpoint: string, secret: string): Record<Client, string> {
  const header = `Authorization: Bearer ${secret}`
  return {
    code: claudeCommand(endpoint, secret),
    desktop: JSON.stringify({ mcpServers: { zerostack: { command: 'npx', args: ['-y', 'mcp-remote', endpoint, '--header', header] } } }, null, 2),
    cursor: JSON.stringify({ mcpServers: { zerostack: { url: endpoint, headers: { Authorization: `Bearer ${secret}` } } } }, null, 2),
    // Clients that speak only stdio: the token goes into a file, never onto the command line.
    stdio: [
      'mkdir -p ~/.config/zerostack',
      `printf '%s' '${secret}' > ~/.config/zerostack/mcp-token && chmod 600 ~/.config/zerostack/mcp-token`,
      `claude mcp add zerostack -- zerostack-mcp --url ${endpoint} --token-file ~/.config/zerostack/mcp-token`,
    ].join('\n'),
  }
}
/** The dated default name, numbered when a token of the same day already has it, so a second
 * connection on one day is still one click. */
export function freeName(base: string, taken: string[]): string {
  const used = new Set(taken.map((n) => n.trim().toLowerCase()))
  if (!used.has(base.toLowerCase())) return base
  for (let i = 2; ; i++) if (!used.has(`${base} (${i})`.toLowerCase())) return `${base} (${i})`
}

type Client = 'code' | 'desktop' | 'cursor' | 'stdio'
const CLIENTS: Client[] = ['code', 'desktop', 'cursor', 'stdio']

/** One click by default: a dated name, full management, every site, 90 days. Everything else
 * waits under Advanced. */
function NewToken({ taken, onDone }: { taken: string[]; onDone: () => void }) {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const sites = useSites()
  const [name, setName] = useState(() => freeName(t('mcp.defaultName', { date: new Intl.DateTimeFormat(lang, { day: 'numeric', month: 'short' }).format(new Date()) }), taken))
  const [preset, setPreset] = useState<Preset>('operator')
  const [custom, setCustom] = useState<Set<McpScope>>(new Set(['read']))
  const [someSites, setSomeSites] = useState(false)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [expiry, setExpiry] = useState<(typeof EXPIRY)[number]>('90')
  const [confirm, setConfirm] = useState(false)
  const [created, setCreated] = useState<McpTokenCreated | null>(null)
  const [client, setClient] = useState<Client>('code')
  const scopes = preset === 'custom' ? SCOPES.filter((s) => custom.has(s)) : [...presets[preset]]
  const create = useMutation({
    mutationFn: () =>
      api<McpTokenCreated>('POST', '/api/mcp/tokens', {
        name: name.trim(),
        scopes,
        sites: someSites ? [...picked] : [],
        expires_in_days: expiry === 'never' ? null : Number(expiry),
        confirm_publish: confirm,
      }),
    onSuccess: (r) => {
      setCreated(r)
      void qc.invalidateQueries({ queryKey: mcpKeys.tokens })
    },
  })

  if (created) {
    const snippets = clientSnippets(created.endpoint, created.secret)
    return (
      <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4">
        <p className="text-sm">{t('mcp.created.once')}</p>
        <div role="tablist" data-slot="scroll-row" aria-label={t('mcp.created.client')} className="shadow-border flex gap-1 overflow-x-auto shadow-[inset_0_-1px_0] [scrollbar-width:none]">
          {CLIENTS.map((c) => (
            <button
              key={c}
              type="button"
              role="tab"
              id={`mcp-tab-${c}`}
              aria-selected={client === c}
              aria-controls="mcp-snippet"
              onClick={() => setClient(c)}
              className="focus-visible:ring-ring/50 shrink-0 border-b-2 whitespace-nowrap border-transparent px-3 py-2 text-sm outline-none focus-visible:ring-[3px] aria-selected:border-primary aria-selected:font-medium pointer-coarse:min-h-11"
            >
              {t(`mcp.client.${c}` as MessageKey)}
            </button>
          ))}
        </div>
        <div role="tabpanel" id="mcp-snippet" aria-labelledby={`mcp-tab-${client}`} className="grid gap-2">
          <Copyable label={t(`mcp.client.${client}.where` as MessageKey)} value={snippets[client]} block />
          {client === 'stdio' && <GuideLink guide="mcp-stdio" />}
        </div>
        <Button className="w-fit" onClick={onDone}>
          {t('mcp.created.done')}
        </Button>
      </div>
    )
  }

  const sitesMissing = someSites && picked.size === 0
  return (
    <form
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        create.mutate()
      }}
    >
      <p className="text-muted-foreground text-sm">{t('mcp.connect.explain')}</p>
      <ErrorAlert message={create.isError ? errorMessage(t, create.error) : ''} />
      <Button type="submit" className="w-fit" disabled={create.isPending || !name.trim() || sitesMissing || scopes.length === 0} aria-busy={create.isPending || undefined}>
        {create.isPending && <RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" />}
        {create.isPending ? t('mcp.form.creating') : t('mcp.connect.go')}
      </Button>

      <details className="group border-t pt-4">
        <summary className="text-muted-foreground w-fit text-sm font-medium pointer-coarse:flex pointer-coarse:min-h-11 pointer-coarse:items-center">{t('mcp.advanced')}</summary>
        <div className="mt-4 grid gap-5">
          <Field id="mcp-name" label={t('mcp.form.name')} required maxLength={60} value={name} onChange={(e) => setName(e.target.value)} />
          <div className="grid gap-2">
            <Label htmlFor="mcp-access">{t('mcp.form.access')}</Label>
            <Select
              id="mcp-access"
              value={preset}
              onChange={(v) => setPreset(v as Preset)}
              options={[
                { value: 'operator', label: t('mcp.preset.operator') },
                { value: 'editor', label: t('mcp.preset.editor') },
                { value: 'read', label: t('mcp.preset.read') },
                { value: 'custom', label: t('mcp.preset.custom') },
              ]}
            />
            <ul className="grid divide-y border-y">
              {SCOPES.map((s) => {
                const on = scopes.includes(s)
                const fixed = preset !== 'custom' || s === 'read'
                return (
                  <li key={s}>
                    <label className="flex items-start gap-3 py-2.5 text-sm pointer-coarse:min-h-11">
                      <input
                        type="checkbox"
                        className="accent-primary mt-0.5 size-4 shrink-0"
                        checked={on}
                        disabled={fixed}
                        onChange={(e) => setCustom((c) => toggle(c, s, e.target.checked) as Set<McpScope>)}
                      />
                      <span className="grid gap-0.5">
                        <span className="font-medium">{t(scopeLabel(s))}</span>
                        <span className="text-muted-foreground text-xs">{t(`mcp.scope.${s}.desc` as MessageKey)}</span>
                      </span>
                    </label>
                  </li>
                )
              })}
            </ul>
          </div>
          <div className="grid gap-2">
            <Label htmlFor="mcp-sites">{t('mcp.form.sites')}</Label>
            <Select
              id="mcp-sites"
              value={someSites ? 'some' : 'all'}
              onChange={(v) => setSomeSites(v === 'some')}
              options={[
                { value: 'all', label: t('mcp.form.sitesAll') },
                { value: 'some', label: t('mcp.form.sitesSome') },
              ]}
            />
            {someSites && (
              <fieldset className="grid gap-1">
                <legend className="text-muted-foreground mb-1 text-xs">{t('mcp.form.sitesPick')}</legend>
                {sites.isPending && <Skeleton className="h-10 w-full" />}
                <ul className="grid max-h-60 divide-y overflow-y-auto border-y">
                  {(sites.data ?? []).map((site) => (
                    <li key={site.id}>
                      <label className="flex items-center gap-3 py-2 text-sm pointer-coarse:min-h-11">
                        <input
                          type="checkbox"
                          className="accent-primary size-4 shrink-0"
                          checked={picked.has(site.id)}
                          onChange={(e) => setPicked((p) => toggle(p, site.id, e.target.checked))}
                        />
                        <span className="min-w-0 break-words">{site.name}</span>
                      </label>
                    </li>
                  ))}
                </ul>
              </fieldset>
            )}
          </div>
          <div className="grid gap-2">
            <Label htmlFor="mcp-expiry">{t('mcp.form.expiry')}</Label>
            <Select
              id="mcp-expiry"
              value={expiry}
              onChange={(v) => setExpiry(v as (typeof EXPIRY)[number])}
              options={EXPIRY.map((d) => ({ value: d, label: d === 'never' ? t('mcp.form.never') : t('mcp.form.days', { count: Number(d) }) }))}
            />
            {expiry === 'never' && (
              <Notice kind="warn">
                <p>{t('mcp.form.neverWarn')}</p>
              </Notice>
            )}
          </div>
          <label className="flex items-start gap-3 text-sm pointer-coarse:min-h-11">
            <input type="checkbox" className="accent-primary mt-0.5 size-4 shrink-0" checked={confirm} onChange={(e) => setConfirm(e.target.checked)} />
            <span className="grid gap-0.5">
              <span className="font-medium">{t('mcp.form.confirm')}</span>
              <span className="text-muted-foreground text-xs">{t('mcp.form.confirmHint')}</span>
            </span>
          </label>
        </div>
      </details>
    </form>
  )
}
