import { expect, it } from 'vitest'
import en from '@/locales/en.json'
import tr from '@/locales/tr.json'
import { createTranslator, type Catalog } from '@/i18n/i18n'
import type { CloudflareAttackStatus } from '@/api/types'
import {
  attackHosts,
  attackUnproxiedDomains,
  botFieldText,
  botPlanText,
  botResultToast,
  botValueText,
  formatElapsed,
  protectionReasonText,
  securityLevelText,
} from './cloudflare-protection'

const tEn = createTranslator('en', en as Catalog)
const tTr = createTranslator('tr', tr as Catalog)

it('formats how long a switch has been on in two units', () => {
  const base = 1_000_000
  expect(formatElapsed(tEn, base, base + 45_000)).toBe('45s')
  expect(formatElapsed(tEn, base, base + 90_000)).toBe('1m')
  expect(formatElapsed(tEn, base, base + (2 * 60 + 5) * 60_000)).toBe('2h 5m')
  expect(formatElapsed(tEn, base, base + 26 * 3_600_000)).toBe('1d 2h')
  expect(formatElapsed(tTr, base, base + (2 * 60 + 5) * 60_000)).toBe('2 sa 5 dk')
})

it('names security levels, plans and bot values in the panel language', () => {
  expect(securityLevelText(tEn, 'high')).toBe('High')
  expect(securityLevelText(tEn, '')).toBe('Unknown')
  expect(securityLevelText(tTr, 'under_attack')).toBe('Saldırı altında')
  expect(botPlanText(tEn, 'enterprise_bm')).toBe('Enterprise')
  expect(botPlanText(tTr, 'business')).toBe('Business')
  expect(botFieldText(tEn, 'sbfm_definitely_automated')).toBe('Definitely automated bots')
  expect(botFieldText(tEn, 'unknown_field')).toBe('unknown field')
  expect(botValueText(tEn, true)).toBe('On')
  expect(botValueText(tEn, false)).toBe('Off')
  expect(botValueText(tEn, 'managed_challenge')).toBe('Managed challenge')
  expect(botValueText(tEn, 'raw')).toBe('raw')
})

it('translates protection reasons with readable permission labels', () => {
  expect(protectionReasonText(tEn, 'cloudflare.not_configured')).toBe('No Cloudflare account is connected.')
  expect(protectionReasonText(tEn, 'cloudflare.missing_permission', 'bot_edit')).toBe(
    'The Cloudflare token is missing a permission: Bot Management: Edit.',
  )
  expect(protectionReasonText(tEn, '')).toBe('Cloudflare returned an error.')
})

it('finds the hosts an attack rule touches and the ones whose proxy is off', () => {
  const attack: CloudflareAttackStatus = {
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
        domains: [
          { domain: 'a.example.com', proxied: true },
          { domain: 'b.example.com', proxied: false },
        ],
        enabled: false,
        effective: false,
        enabled_at: 0,
        old_security_level: '',
        zone_security_level: 'high',
      },
      {
        zone_id: 'z2',
        zone_name: 'example.net',
        account_id: 'cf_2',
        account_label: 'Other',
        domains: [{ domain: 'a.example.com', proxied: null }],
        enabled: false,
        effective: false,
        enabled_at: 0,
        old_security_level: '',
        zone_security_level: 'medium',
      },
    ],
    unmatched_domains: [],
  }
  expect(attackUnproxiedDomains(attack)).toEqual(['b.example.com'])
  expect(attackHosts(attack)).toEqual(['a.example.com', 'b.example.com'])
})

it('tells what bot protection left on or untouched', () => {
  const base = { requested: true, enabled: true, changed: true, skipped: [] }
  expect(botResultToast(tEn, base)).toEqual({ text: 'Bot protection is on.', tone: 'ok' })
  expect(botResultToast(tEn, { ...base, requested: false, enabled: false })).toEqual({
    text: 'Bot protection is off.',
    tone: 'ok',
  })
  expect(botResultToast(tEn, { ...base, requested: false, enabled: true })).toEqual({
    text: 'Bot protection is still on; settings changed in Cloudflare were left alone.',
    tone: 'error',
  })
  expect(botResultToast(tEn, { ...base, changed: false })).toEqual({ text: 'Nothing was changed.', tone: 'ok' })
  expect(botResultToast(tEn, { ...base, skipped: [{ field: 'x' }] }).text).toBe(
    'Bot protection is on.\nSettings changed in Cloudflare were left alone.',
  )
})
