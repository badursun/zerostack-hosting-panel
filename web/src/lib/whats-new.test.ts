import { describe, expect, it } from 'vitest'
import { releaseBase, WHATS_NEW, whatsNewFor } from './whats-new'

const entries = {
  '0.2.0': { en: ['two'], tr: ['iki'] },
  '0.3.0': { en: ['three'] },
  '0.4.0': { en: ['four'], tr: ['dört'] },
}

describe('whatsNewFor', () => {
  it('shows the running release once, and nothing after it was seen', () => {
    expect(whatsNewFor('v0.2.0', '', 'en', entries)).toEqual([{ version: '0.2.0', items: ['two'] }])
    expect(whatsNewFor('v0.2.0', '0.2.0', 'en', entries)).toEqual([])
  })
  it('combines skipped releases, newest first, and never shows a release ahead of the running one', () => {
    expect(whatsNewFor('v0.3.0', '0.1.0', 'tr', entries)).toEqual([
      { version: '0.3.0', items: ['three'] },
      { version: '0.2.0', items: ['iki'] },
    ])
  })
  it('treats a release candidate as its release', () => {
    expect(whatsNewFor('v0.4.0-rc.2', '0.3.0', 'en', entries)).toEqual([{ version: '0.4.0', items: ['four'] }])
    expect(whatsNewFor('v0.4.0', '0.4.0', 'en', entries)).toEqual([])
  })
  it('shows nothing on development builds', () => {
    for (const v of ['dev', '', undefined, 'v0.4.0-3-gabc1234', 'v0.4.0-dirty']) expect(whatsNewFor(v, '', 'en', entries)).toEqual([])
  })
  it('reads releases and candidates only', () => {
    expect(releaseBase('v1.2.3-rc.4')).toBe('1.2.3')
    expect(releaseBase('1.2.3')).toBe('1.2.3')
    expect(releaseBase('v1.2')).toBe('')
  })
})

// Every release adds its list; scripts/check-whats-new.sh refuses a release tag without one.
describe('the lists', () => {
  it('have a file name that is a release, and three to six short items in English and Turkish', () => {
    expect(Object.keys(WHATS_NEW).length).toBeGreaterThan(0)
    for (const [version, entry] of Object.entries(WHATS_NEW)) {
      expect(releaseBase(version), version).toBe(version)
      expect(Object.keys(entry).toSorted(), version).toEqual(['en', 'tr'])
      for (const items of Object.values(entry)) {
        expect(items.length, version).toBeGreaterThanOrEqual(3)
        expect(items.length, version).toBeLessThanOrEqual(6)
        for (const item of items) expect(item.length, `${version}: ${item}`).toBeLessThanOrEqual(200)
      }
      expect(entry.en?.length, version).toBe(entry.tr?.length)
    }
  })
  it('include the 0.2.0 release', () => {
    expect(WHATS_NEW['0.2.0']).toBeDefined()
  })
})
