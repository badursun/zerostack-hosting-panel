/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { GUIDE_NAMES, guideFile, guideRef, guideUrl } from './guides'

const guidesDir = resolve(process.cwd(), '../deploy/guides')

describe('guide links', () => {
  it('uses the running release tag and falls back to develop on other builds', () => {
    expect(guideRef('v0.2.0')).toBe('v0.2.0')
    expect(guideRef('v1.0.0-rc.1')).toBe('v1.0.0-rc.1')
    for (const version of [undefined, '', 'dev', 'edge-abc123', 'v0.2.0-3-g1a2b3c', 'v0.2.0-dirty', '0.2.0', 'vv0.2.0']) {
      expect(guideRef(version), String(version)).toBe('develop')
    }
  })

  it('builds the repository page in the panel language', () => {
    expect(guideUrl('resend', 'en', 'v0.2.0')).toBe(
      'https://github.com/badursun/zerostack-hosting-panel/blob/v0.2.0/deploy/guides/resend.md',
    )
    expect(guideUrl('cloudflare-token', 'tr', 'v0.1.0')).toBe(
      'https://github.com/badursun/zerostack-hosting-panel/blob/v0.1.0/deploy/guides/cloudflare-token.tr.md',
    )
    expect(guideUrl('r2-backups', 'tr', 'edge-abc123')).toBe(
      'https://github.com/badursun/zerostack-hosting-panel/blob/develop/deploy/guides/r2-backups.tr.md',
    )
    expect(guideUrl('smtp', 'en')).toBe(
      'https://github.com/badursun/zerostack-hosting-panel/blob/develop/deploy/guides/smtp.md',
    )
  })

  it('points every guide and language at a file in deploy/guides', () => {
    const readme = readFileSync(resolve(guidesDir, 'README.md'), 'utf8')
    for (const name of GUIDE_NAMES) {
      for (const lang of ['en', 'tr'] as const) {
        const file = guideFile(name, lang)
        expect(guideUrl(name, lang, 'v0.2.0').endsWith(`/deploy/guides/${file}`)).toBe(true)
        const text = readFileSync(resolve(guidesDir, file), 'utf8')
        expect(text.trim().length, file).toBeGreaterThan(0)
        expect(readme, `README links ${file}`).toContain(`(${file})`)
      }
      expect(guideFile(name, 'tr')).toBe(`${name}.tr.md`)
      expect(guideFile(name, 'en')).toBe(`${name}.md`)
    }
  })
})
