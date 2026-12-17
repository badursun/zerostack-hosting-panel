import { describe, expect, it } from 'vitest'
import en from '@/locales/en.json'
import tr from '@/locales/tr.json'
import { createTranslator, negotiate, type Catalog } from './i18n'

describe('negotiate', () => {
  it('picks the first supported base language', () => {
    expect(negotiate(['de-DE', 'tr-TR', 'en'])).toBe('tr')
    expect(negotiate(['fr'])).toBe('en')
    expect(negotiate([])).toBe('en')
  })
})

describe('translator', () => {
  it('interpolates parameters', () => {
    const t = createTranslator('tr', tr as Catalog)
    expect(t('shell.version', { version: '0.1.0' })).toBe('Sürüm 0.1.0')
  })

  it('selects plural forms by CLDR rules', () => {
    const t = createTranslator('en', en as Catalog)
    expect(t('sites.count', { count: 1 })).toBe('1 site')
    expect(t('sites.count', { count: 3 })).toBe('3 sites')
  })

  it('falls back to English for keys missing in a catalog', () => {
    const t = createTranslator('tr', {} as Catalog)
    expect(t('language.label')).toBe('Language')
  })
})
