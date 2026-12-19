import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { ToastProvider } from '@/ui/toast'
import type {
  CloudflareAttackStatus,
  CloudflareBotApplyResult,
  CloudflareBotPreview,
  CloudflareBotStatus,
  CloudflareProtection,
  CloudflareSiteStatus,
} from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { CloudflareProtectionTools } from './CloudflareProtection'

const SITE_STATUS: CloudflareSiteStatus = {
  configured: true,
  auto_purge: false,
  domains: [
    {
      domain: 'a.example.com',
      zone_found: true,
      zone_id: 'z1',
      zone_name: 'example.com',
      account_id: 'cf_1',
      account_label: 'Production',
      proxied: true,
      ssl_mode: 'strict',
      warnings: [],
    },
  ],
  missing_permissions: [],
  account_problems: [],
  certificate_available: false,
}

function attackOf(patch: Partial<CloudflareAttackStatus> = {}): CloudflareAttackStatus {
  return {
    available: true,
    reason: '',
    missing_permission: '',
    enabled: false,
    partial: false,
    effective: false,
    enabled_at: 0,
    zones: [
      {
        zone_id: 'z1',
        zone_name: 'example.com',
        account_id: 'cf_1',
        account_label: 'Production',
        domains: [{ domain: 'a.example.com', proxied: true }],
        enabled: false,
        effective: false,
        enabled_at: 0,
        old_security_level: '',
        zone_security_level: 'high',
      },
    ],
    unmatched_domains: [],
    ...patch,
  }
}

function botOf(patch: Partial<CloudflareBotStatus> = {}): CloudflareBotStatus {
  return {
    available: true,
    reason: '',
    missing_permission: '',
    zone_id: 'z1',
    zone_name: 'example.com',
    account_id: 'cf_1',
    account_label: 'Production',
    plan: 'free',
    enabled: false,
    enabled_externally: false,
    managed_by_us: false,
    enabled_at: 0,
    zone_sites: [
      { id: 's_1', name: 'Example', domains: ['a.example.com'] },
      { id: 's_2', name: 'Second', domains: ['b.example.com'] },
    ],
    panel_affected: false,
    panel_host: 'panel.example.com',
    ...patch,
  }
}

function protectionOf(patch: Partial<CloudflareProtection> = {}): CloudflareProtection {
  return {
    configured: true,
    optional_missing_permissions: [],
    attack: attackOf(),
    bot: botOf(),
    ...patch,
  }
}

let protectionData: CloudflareProtection
let attackCalls: boolean[]
let previewCalls: boolean[]
let applyCalls: { enabled: boolean; confirm: string }[]
let checkCalls: string[]
let holdAttack: boolean
let releaseAttack: (() => void) | null
let holdApply: boolean
let releaseApply: (() => void) | null
let attackResult: (enabled: boolean) => CloudflareAttackStatus
let previewQueue: { status?: number; body: CloudflareBotPreview | { error: { code: string } } }[]
let applyQueue: { status?: number; body: CloudflareBotApplyResult | { error: { code: string } } }[]
let botPreviewDefault: CloudflareBotPreview | null

function previewFor(enabled: boolean): CloudflareBotPreview {
  return (
    botPreviewDefault ?? {
      enabled,
      available: true,
      reason: '',
      missing_permission: '',
      zone_id: 'z1',
      zone_name: 'example.com',
      account_id: 'cf_1',
      account_label: 'Production',
      plan: 'free',
      current_enabled: !enabled,
      enabled_externally: false,
      managed_by_us: !enabled,
      zone_sites: protectionData.bot.zone_sites,
      panel_affected: protectionData.bot.panel_affected,
      panel_host: protectionData.bot.panel_host,
      changes: [{ field: 'fight_mode', old: !enabled, new: enabled }],
      skipped: [],
      confirm: `confirm-${enabled ? 'on' : 'off'}`,
    }
  )
}

function applyFor(enabled: boolean, preview: CloudflareBotPreview): CloudflareBotApplyResult {
  return {
    requested: enabled,
    enabled,
    changed: true,
    zone_id: preview.zone_id,
    zone_name: preview.zone_name,
    account_id: preview.account_id,
    account_label: preview.account_label,
    plan: preview.plan,
    zone_sites: preview.zone_sites,
    panel_affected: preview.panel_affected,
    panel_host: preview.panel_host,
    managed_by_us: enabled,
    enabled_externally: false,
    changes: preview.changes,
    skipped: preview.skipped,
  }
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  protectionData = protectionOf()
  attackCalls = []
  previewCalls = []
  applyCalls = []
  checkCalls = []
  holdAttack = false
  releaseAttack = null
  holdApply = false
  releaseApply = null
  previewQueue = []
  applyQueue = []
  botPreviewDefault = null
  attackResult = (enabled) => {
    const stamp = enabled ? 1_700_000_000_000 : 0
    const zones = protectionData.attack.zones.map((zone) => ({
      ...zone,
      enabled,
      effective: enabled,
      enabled_at: stamp,
      old_security_level: enabled ? zone.zone_security_level : '',
    }))
    return attackOf({ enabled, partial: false, effective: enabled, enabled_at: stamp, zones })
  }
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      const raw = init?.body ? String(init.body) : undefined
      if (method === 'GET' && url.pathname === '/api/sites/s_1/cloudflare/protection') {
        return new Response(JSON.stringify(protectionData), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'GET' && url.pathname === '/api/cloudflare/accounts') {
        return new Response(JSON.stringify({ accounts: [{ id: 'cf_1', label: 'Production', token_hint: '••••1234', created_at: 1 }] }), {
          headers: { 'Content-Type': 'application/json' },
        })
      }
      const permission = /^\/api\/cloudflare\/accounts\/cf_1\/check\/(\w+)$/.exec(url.pathname)?.[1]
      if (method === 'POST' && permission) {
        return new Response(JSON.stringify({ name: permission, status: 'ok' }), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/cloudflare/accounts/cf_1/check') {
        checkCalls.push('cf_1')
        return new Response(
          JSON.stringify({
            zone_id: 'z1',
            zone: 'example.com',
            account_id: 'acc-1',
            zones: 1,
            zone_read: { name: 'zone_read', status: 'ok' },
          }),
          { headers: { 'Content-Type': 'application/json' } },
        )
      }
      if (method === 'PUT' && url.pathname === '/api/sites/s_1/cloudflare/attack') {
        const body = JSON.parse(raw ?? '{}') as { enabled: boolean }
        attackCalls.push(body.enabled)
        if (holdAttack) {
          await new Promise<void>((resolve) => {
            releaseAttack = resolve
          })
        }
        const next = attackResult(body.enabled)
        protectionData = { ...protectionData, attack: next }
        return new Response(JSON.stringify(next), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/cloudflare/bot/preview') {
        const body = JSON.parse(raw ?? '{}') as { enabled: boolean }
        previewCalls.push(body.enabled)
        const queued = previewQueue.shift()
        if (queued) {
          return new Response(JSON.stringify(queued.body), {
            status: queued.status ?? 200,
            headers: { 'Content-Type': 'application/json' },
          })
        }
        return new Response(JSON.stringify(previewFor(body.enabled)), { headers: { 'Content-Type': 'application/json' } })
      }
      if (method === 'POST' && url.pathname === '/api/sites/s_1/cloudflare/bot/apply') {
        const body = JSON.parse(raw ?? '{}') as { enabled: boolean; confirm: string }
        applyCalls.push(body)
        if (holdApply) {
          await new Promise<void>((resolve) => {
            releaseApply = resolve
          })
        }
        const queued = applyQueue.shift()
        if (queued) {
          return new Response(JSON.stringify(queued.body), {
            status: queued.status ?? 200,
            headers: { 'Content-Type': 'application/json' },
          })
        }
        const pv = previewFor(body.enabled)
        const result = applyFor(body.enabled, pv)
        protectionData = {
          ...protectionData,
          bot: {
            ...protectionData.bot,
            enabled: result.enabled,
            managed_by_us: result.managed_by_us,
            enabled_externally: false,
            enabled_at: result.enabled ? 1_700_000_000_000 : 0,
          },
        }
        return new Response(JSON.stringify(result), { headers: { 'Content-Type': 'application/json' } })
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderTools() {
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <SheetStackProvider>
            <CloudflareProtectionTools siteId="s_1" status={SITE_STATUS} />
          </SheetStackProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('lists both tools and sends a permission-missing tool to the token check', async () => {
  protectionData = protectionOf({
    optional_missing_permissions: ['config_edit', 'bot_edit'],
    attack: attackOf({ available: false, reason: 'cloudflare.missing_permission', missing_permission: 'config_edit' }),
    bot: botOf({ available: false, reason: 'cloudflare.missing_permission', missing_permission: 'bot_edit' }),
  })
  renderTools()
  const attackRow = await screen.findByRole('button', { name: /Under attack mode/ })
  expect(attackRow).toHaveTextContent('Permission needed')
  expect(screen.getByRole('button', { name: /Bot protection/ })).toHaveTextContent('Permission needed')
  fireEvent.click(attackRow)
  expect(await screen.findByRole('dialog', { name: 'Permission check' })).toBeInTheDocument()
  await waitFor(() => expect(checkCalls).toEqual(['cf_1']))
  expect(screen.queryByRole('dialog', { name: 'Under attack mode' })).toBeNull()
})

it('turns Under attack mode on only for this site, then shows it as on with duration', async () => {
  holdAttack = true
  renderTools()
  fireEvent.click(await screen.findByRole('button', { name: /Under attack mode/ }))
  const sheet = await screen.findByRole('dialog', { name: 'Under attack mode' })
  expect(await within(sheet).findByText("Only this site's addresses get a browser challenge.")).toBeInTheDocument()
  expect(within(sheet).getByText('The rest of the zone is unchanged.')).toBeInTheDocument()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Turn on' }))

  const confirm = await screen.findByRole('alertdialog', { name: 'Turn on Under attack mode?' })
  expect(confirm).toHaveTextContent("Only this site's hosts: a.example.com. Nothing else in the zone is changed.")
  expect(within(confirm).getByRole('table', { name: 'Security level' })).toHaveTextContent('High')
  expect(confirm).toHaveTextContent('Under attack')
  fireEvent.click(within(confirm).getByRole('button', { name: 'Turn on' }))
  expect(await within(sheet).findByText('Updating Under attack mode…')).toBeInTheDocument()
  expect(attackCalls).toEqual([true])
  await act(async () => releaseAttack?.())
  expect(await screen.findByRole('status')).toHaveTextContent('Under attack mode is on.')
  expect(await within(sheet).findByText('Under attack mode is on for this site.')).toBeInTheDocument()
  expect(within(sheet).getByRole('button', { name: 'Turn off' })).toBeInTheDocument()
})

it('shows a partial Under attack mode in yellow with both Complete and Turn off', async () => {
  protectionData = protectionOf({
    attack: attackOf({
      enabled: true,
      partial: true,
      effective: true,
      enabled_at: Date.now() - 90_000,
      zones: [
        {
          ...attackOf().zones[0]!,
          enabled: true,
          effective: true,
          enabled_at: Date.now() - 90_000,
          old_security_level: 'high',
        },
        {
          ...attackOf().zones[0]!,
          zone_id: 'z2',
          zone_name: 'example.net',
          domains: [{ domain: 'b.example.net', proxied: true }],
        },
      ],
    }),
  })
  renderTools()
  fireEvent.click(await screen.findByRole('button', { name: /Under attack mode/ }))
  const sheet = await screen.findByRole('dialog', { name: 'Under attack mode' })
  expect(await within(sheet).findByText('Under attack mode is partly on for this site.')).toBeInTheDocument()
  expect(within(sheet).getByText(/Not enabled in: example\.net/)).toBeInTheDocument()
  expect(within(sheet).getByRole('button', { name: 'Turn off' })).toBeInTheDocument()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Complete' }))
  const confirm = await screen.findByRole('alertdialog', { name: 'Complete Under attack mode?' })
  expect(confirm).toHaveTextContent('b.example.net')
  fireEvent.click(within(confirm).getByRole('button', { name: 'Complete' }))
  await waitFor(() => expect(attackCalls).toEqual([true]))
})

it('explains why Under attack mode will not work when the proxy is off', async () => {
  protectionData = protectionOf({
    attack: attackOf({
      zones: [
        {
          ...attackOf().zones[0]!,
          domains: [{ domain: 'a.example.com', proxied: false }],
        },
      ],
    }),
  })
  renderTools()
  const row = await screen.findByRole('button', { name: /Under attack mode/ })
  expect(row).toHaveTextContent('No proxy')
  fireEvent.click(row)
  const sheet = await screen.findByRole('dialog', { name: 'Under attack mode' })
  expect(await within(sheet).findByText(/Proxy is off for: a\.example\.com/)).toBeInTheDocument()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Turn on' }))
  const confirm = await screen.findByRole('alertdialog', { name: 'Turn on Under attack mode?' })
  expect(within(confirm).getByText(/Proxy is off for: a\.example\.com/)).toBeInTheDocument()
})

it('previews bot protection with affected sites, panel warning and skipped fields, then applies it', async () => {
  protectionData = protectionOf({ bot: botOf({ panel_affected: true }) })
  botPreviewDefault = {
    ...previewFor(true),
    panel_affected: true,
    panel_host: 'panel.example.com',
    skipped: [{ field: 'sbfm_verified_bots', current: 'block', restore_to: 'allow' }],
  }
  holdApply = true
  renderTools()
  fireEvent.click(await screen.findByRole('button', { name: /Bot protection/ }))
  const sheet = await screen.findByRole('dialog', { name: 'Bot protection' })
  expect(await within(sheet).findByText('Bot protection covers the whole domain.')).toBeInTheDocument()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Turn on' }))

  const confirm = await screen.findByRole('alertdialog', { name: 'Turn on bot protection?' })
  expect(within(confirm).getByText('example.com · Free')).toBeInTheDocument()
  expect(within(confirm).getByText(/The panel \(panel\.example\.com\) and Git webhooks may be affected/)).toBeInTheDocument()
  const sites = within(confirm).getByRole('region', { name: 'Affected sites' })
  expect(within(sites).getByText('Example')).toBeInTheDocument()
  expect(within(sites).getByText('a.example.com')).toBeInTheDocument()
  expect(within(sites).getByText('Second')).toBeInTheDocument()
  expect(within(sites).getByText('b.example.com')).toBeInTheDocument()
  expect(confirm).toHaveTextContent('Bot Fight Mode')
  expect(confirm).toHaveTextContent('Changed by hand in Cloudflare; ZeroStack will not touch it.')
  expect(confirm).toHaveTextContent('Verified bots: Block')
  expect(previewCalls).toEqual([true])

  fireEvent.click(within(confirm).getByRole('button', { name: 'Turn on' }))
  expect(await within(sheet).findByText('Updating bot protection…')).toBeInTheDocument()
  expect(applyCalls).toEqual([{ enabled: true, confirm: 'confirm-on' }])
  await act(async () => releaseApply?.())
  expect(await screen.findByRole('status')).toHaveTextContent('Bot protection is on.')
  expect(await within(sheet).findByText('Bot protection is on.')).toBeInTheDocument()
  expect(within(sheet).getByRole('button', { name: 'Turn off' })).toBeInTheDocument()
})

it('does not offer to turn off bot protection that was enabled outside ZeroStack', async () => {
  protectionData = protectionOf({
    bot: botOf({ enabled: true, enabled_externally: true, managed_by_us: false }),
  })
  renderTools()
  const row = await screen.findByRole('button', { name: /Bot protection/ })
  expect(row).toHaveTextContent('On in Cloudflare')
  fireEvent.click(row)
  const sheet = await screen.findByRole('dialog', { name: 'Bot protection' })
  expect(await within(sheet).findByText('Bot protection is on in Cloudflare, outside ZeroStack.')).toBeInTheDocument()
  expect(within(sheet).getByText('It cannot be turned off from here.')).toBeInTheDocument()
  expect(within(sheet).queryByRole('button', { name: 'Turn off' })).toBeNull()
})

it('says when bot protection is not available on this plan', async () => {
  protectionData = protectionOf({
    bot: botOf({ available: false, reason: 'cloudflare.bot_unsupported', plan: 'enterprise_bm' }),
  })
  renderTools()
  const row = await screen.findByRole('button', { name: /Bot protection/ })
  expect(row).toHaveTextContent('Not on this plan')
  fireEvent.click(row)
  const sheet = await screen.findByRole('dialog', { name: 'Bot protection' })
  expect(await within(sheet).findByText('Not available on this plan (Enterprise).')).toBeInTheDocument()
})

it('refreshes the bot preview after protection changes on apply', async () => {
  protectionData = protectionOf()
  const first = { ...previewFor(true), confirm: 'old-confirm' }
  const second = { ...previewFor(true), confirm: 'new-confirm' }
  previewQueue = [
    { body: first },
    { body: second },
  ]
  applyQueue = [
    { status: 409, body: { error: { code: 'cloudflare.protection_changed' } } },
  ]
  renderTools()
  fireEvent.click(await screen.findByRole('button', { name: /Bot protection/ }))
  const sheet = await screen.findByRole('dialog', { name: 'Bot protection' })
  fireEvent.click(await within(sheet).findByRole('button', { name: 'Turn on' }))
  const confirm = await screen.findByRole('alertdialog', { name: 'Turn on bot protection?' })
  fireEvent.click(within(confirm).getByRole('button', { name: 'Turn on' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('The Cloudflare protection settings changed after the preview')
  expect(await screen.findByRole('alertdialog', { name: 'Turn on bot protection?' })).toBeInTheDocument()
  expect(previewCalls).toEqual([true, true])
  expect(applyCalls).toEqual([{ enabled: true, confirm: 'old-confirm' }])
})
