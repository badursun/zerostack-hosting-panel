import { describe, expect, it } from 'vitest'
import type { PerformanceAnalysis } from '@/api/types'
import en from '@/locales/en.json'
import tr from '@/locales/tr.json'
import { createTranslator, type Catalog } from '@/i18n/i18n'
import { analysisFindings } from './performance'

const analysis: PerformanceAnalysis = {
  files: 1,
  source_bytes: 100,
  transfer_bytes: 100,
  savings_bytes: 0,
  immutable_files: 0,
  revalidate_files: 1,
  compressible_without_derivatives: [],
  unfingerprinted_assets: [],
  large_files: [],
  large_images: [],
  oversized_images: [],
  missing_references: [],
  forms_disabled: [{ from: '/contact.html', target: '/_zerostack/form-helper.js', path: '/_zerostack/form-helper.js' }],
  missing_charset: [],
  mixed_content: [],
  absolute_links: [],
  asp_links: [],
}

describe('analysisFindings', () => {
  it('shows a form on a page while forms are off as its own broken finding', () => {
    const findings = analysisFindings(createTranslator('en', en as Catalog), 'en', analysis)
    const finding = findings.find((f) => f.id === 'formsDisabled')
    expect(finding?.level).toBe('bad')
    expect(finding?.title).toBe('Forms are off: this form cannot be sent')
    expect(finding?.fix).toContain('Turn forms on')
    expect(finding?.items[0]?.detail).toBe('/_zerostack/form-helper.js')
    expect(findings.find((f) => f.id === 'missingReferences')).toBeUndefined()

    const turkish = analysisFindings(createTranslator('tr', tr as Catalog), 'tr', analysis).find((f) => f.id === 'formsDisabled')
    expect(turkish?.title).toBe('Formlar kapalı: bu form gönderilemez')
  })

  it('reports files that were skipped as a warning finding', () => {
    const withSkipped = { ...analysis, skipped: [{ path: '/huge.html', reason: 'parse_too_large' }] }
    const finding = analysisFindings(createTranslator('en', en as Catalog), 'en', withSkipped).find((f) => f.id === 'skipped')
    expect(finding?.level).toBe('warn')
    expect(finding?.items[0]).toMatchObject({ title: '/huge.html', detail: 'skipped: too large to read' })
    const turkish = analysisFindings(createTranslator('tr', tr as Catalog), 'tr', withSkipped).find((f) => f.id === 'skipped')
    expect(turkish?.items[0]?.detail).toBe('atlandı: okunması için çok büyük')
  })

  it('reports an address with two files as a warning in the files sheet', () => {
    const withDouble = { ...analysis, double_pages: [{ path: '/team', html: '/team.html', index: '/team/index.html' }] }
    const finding = analysisFindings(createTranslator('en', en as Catalog), 'en', withDouble).find((f) => f.id === 'doublePages')
    expect(finding).toMatchObject({ level: 'warn', place: 'files', title: 'Two files for one address' })
    expect(finding?.items[0]).toMatchObject({ title: '/team', detail: '/team.html · /team/index.html' })
  })
})
