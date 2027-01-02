import type { PerformanceAnalysis } from '@/api/types'
import type { Language, MessageKey, Translate } from '@/i18n/i18n'
import { formatBytes } from './format'

export type FindingId =
  | 'compressible'
  | 'unfingerprinted'
  | 'largeFiles'
  | 'largeImages'
  | 'oversizedImages'
  | 'missingReferences'
  | 'formsDisabled'
  | 'caseLinks'
  | 'doublePages'
  | 'wrongCharset'
  | 'encodings'
  | 'missingCharset'
  | 'mixedContent'
  | 'absoluteLinks'
  | 'aspLinks'
  | 'unnamed'
  | 'skipped'

export type FindingItem = { key: string; title: string; detail?: string }
/** How much it matters: broken for visitors, slows the site down, or only good to know. */
export type FindingLevel = 'bad' | 'warn' | 'info'
/** `place` is the sheet where it is put right, if there is one. */
export type Finding = { id: FindingId; level: FindingLevel; place?: 'files' | 'redirects'; title: string; fix: string; items: FindingItem[] }

const kinds: Record<FindingId, { level: FindingLevel; place?: 'files' | 'redirects' }> = {
  missingReferences: { level: 'bad', place: 'files' },
  formsDisabled: { level: 'bad', place: 'files' },
  mixedContent: { level: 'bad', place: 'files' },
  aspLinks: { level: 'bad', place: 'redirects' },
  largeFiles: { level: 'warn', place: 'files' },
  largeImages: { level: 'warn', place: 'files' },
  oversizedImages: { level: 'warn', place: 'files' },
  missingCharset: { level: 'warn', place: 'files' },
  wrongCharset: { level: 'bad', place: 'files' },
  caseLinks: { level: 'info', place: 'files' },
  doublePages: { level: 'warn', place: 'files' },
  encodings: { level: 'info' },
  compressible: { level: 'info' },
  unfingerprinted: { level: 'info' },
  absoluteLinks: { level: 'info' },
  unnamed: { level: 'info', place: 'files' },
  skipped: { level: 'warn' },
}

/** The kinds of findings to do something about. */
export const problemCount = (findings: Finding[]) => findings.filter((f) => f.level !== 'info').length

function reasonText(t: Translate, reason: string): string {
  const key = `performance.reason.${reason}` as MessageKey
  const text = t(key)
  return text === key ? t('performance.reason.other') : text
}

/** The measured findings and their plain-language advice, one row per kind. */
export function analysisFindings(t: Translate, lang: Language, a: PerformanceAnalysis): Finding[] {
  const out: Finding[] = []
  const push = (id: FindingId, titleKey: MessageKey, fixKey: MessageKey, items: FindingItem[]) => {
    if (items.length > 0) out.push({ id, ...kinds[id], title: t(titleKey), fix: t(fixKey), items })
  }
  const bytes = (size: number) => formatBytes(lang, size)
  push(
    'compressible',
    'performance.finding.compressible',
    'performance.fix.compressible',
    a.compressible_without_derivatives.map((item) => ({
      key: `${item.path}:${item.reason}`,
      title: item.path,
      detail: t('performance.item.sizeAndReason', { size: bytes(item.size), reason: reasonText(t, item.reason) }),
    })),
  )
  push(
    'unfingerprinted',
    'performance.finding.unfingerprinted',
    'performance.fix.unfingerprinted',
    a.unfingerprinted_assets.map((item) => ({
      key: item.path,
      title: item.path,
      detail: bytes(item.size),
    })),
  )
  push(
    'largeFiles',
    'performance.finding.largeFiles',
    'performance.fix.largeFiles',
    a.large_files.map((item) => ({ key: item.path, title: item.path, detail: bytes(item.size) })),
  )
  push(
    'largeImages',
    'performance.finding.largeImages',
    'performance.fix.largeImages',
    a.large_images.map((item) => ({ key: item.path, title: item.path, detail: bytes(item.size) })),
  )
  push(
    'oversizedImages',
    'performance.finding.oversizedImages',
    'performance.fix.oversizedImages',
    a.oversized_images.map((item) => ({
      key: `${item.path}:${item.width}x${item.height}`,
      title: item.path,
      detail: t('performance.item.sizeAndDimensions', {
        size: bytes(item.size),
        width: item.width,
        height: item.height,
      }),
    })),
  )
  push(
    'missingReferences',
    'performance.finding.missingReferences',
    'performance.fix.missingReferences',
    a.missing_references.map((item) => ({
      key: `${item.from}|${item.target}|${item.path}`,
      title: t('performance.item.reference', { from: item.from, target: item.target }),
      detail: item.path,
    })),
  )
  push(
    'formsDisabled',
    'performance.finding.formsDisabled',
    'performance.fix.formsDisabled',
    (a.forms_disabled ?? []).map((item) => ({
      key: `${item.from}|${item.target}|${item.path}`,
      title: t('performance.item.reference', { from: item.from, target: item.target }),
      detail: item.path,
    })),
  )
  push(
    'caseLinks',
    'performance.finding.caseLinks',
    'performance.fix.caseLinks',
    (a.case_links ?? []).map((item) => ({
      key: `${item.from}|${item.target}`,
      title: t('performance.item.reference', { from: item.from, target: item.target }),
      detail: item.actual,
    })),
  )
  push(
    'doublePages',
    'performance.finding.doublePages',
    'performance.fix.doublePages',
    (a.double_pages ?? []).map((item) => ({ key: item.path, title: item.path, detail: `${item.html} · ${item.index}` })),
  )
  push(
    'wrongCharset',
    'performance.finding.wrongCharset',
    'performance.fix.wrongCharset',
    (a.wrong_charset ?? []).map((path) => ({ key: path, title: path })),
  )
  push(
    'encodings',
    'performance.finding.encodings',
    'performance.fix.encodings',
    (a.encodings ?? []).map((item) => ({ key: item.path, title: item.path, detail: item.encoding })),
  )
  push(
    'missingCharset',
    'performance.finding.missingCharset',
    'performance.fix.missingCharset',
    a.missing_charset.map((path) => ({ key: path, title: path })),
  )
  push(
    'mixedContent',
    'performance.finding.mixedContent',
    'performance.fix.mixedContent',
    a.mixed_content.map((item) => ({
      key: `${item.from}|${item.url}`,
      title: item.url,
      detail: t('performance.item.onPage', { page: item.from }),
    })),
  )
  push(
    'absoluteLinks',
    'performance.finding.absoluteLinks',
    'performance.fix.absoluteLinks',
    a.absolute_links.map((item) => ({
      key: `${item.from}|${item.url}`,
      title: item.url,
      detail: t('performance.item.onPage', { page: item.from }),
    })),
  )
  push(
    'aspLinks',
    'performance.finding.aspLinks',
    'performance.fix.aspLinks',
    a.asp_links.map((item) => ({
      key: `${item.from}|${item.target}|${item.path}`,
      title: t('performance.item.reference', { from: item.from, target: item.target }),
      detail: item.path,
    })),
  )
  push(
    'unnamed',
    'performance.finding.unnamed',
    'performance.fix.unnamed',
    (a.unnamed_files ?? []).map((item) => ({ key: item.path, title: item.path, detail: bytes(item.size) })),
  )
  push(
    'skipped',
    'performance.finding.skipped',
    'performance.fix.skipped',
    (a.skipped ?? []).map((item) => ({ key: item.path, title: item.path, detail: reasonText(t, item.reason) })),
  )
  return out
}

export function loadtestErrorText(t: Translate, code: string | undefined): string {
  if (!code) return t('errors.loadtest.failed')
  const key = `errors.${code}` as MessageKey
  const text = t(key)
  return text === key ? t('errors.loadtest.failed') : text
}

export function formatRps(lang: Language, value: number): string {
  return new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(value)
}

export function formatMs(lang: Language, value: number): string {
  return new Intl.NumberFormat(lang, {
    style: 'unit',
    unit: 'millisecond',
    unitDisplay: 'short',
    maximumFractionDigits: 1,
  }).format(value)
}

export function formatPercent(lang: Language, ratio: number): string {
  return new Intl.NumberFormat(lang, { style: 'percent', maximumFractionDigits: 1 }).format(ratio)
}

export function formatSignedBytes(lang: Language, value: number): string {
  const sign = value > 0 ? '+' : value < 0 ? '−' : ''
  return `${sign}${formatBytes(lang, Math.abs(value))}`
}
