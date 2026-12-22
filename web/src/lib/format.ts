import type { Language } from '@/i18n/i18n'

/** Formats a YYYY-MM-DD calendar date for display (no time zone shift). */
export function formatDate(lang: Language, ymd: string): string {
  const [y, m, d] = ymd.split('-').map(Number)
  if (!y || !m || !d) return ymd
  return new Intl.DateTimeFormat(lang, { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' }).format(
    new Date(Date.UTC(y, m - 1, d)),
  )
}

export function formatDateTime(lang: Language, iso: string | number): string {
  return new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(iso))
}

/** The calendar date of a moment, e.g. when a certificate expires. */
export function formatTimestampDate(lang: Language, ms: number): string {
  return new Intl.DateTimeFormat(lang, { dateStyle: 'medium' }).format(new Date(ms))
}

export function formatBytes(lang: Language, n: number): string {
  const units = ['byte', 'kilobyte', 'megabyte', 'gigabyte'] as const
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return new Intl.NumberFormat(lang, { style: 'unit', unit: units[i], unitDisplay: 'short', maximumFractionDigits: i ? 1 : 0 }).format(v)
}

/** The business time zone sent with the session; calendar days follow it, not the browser. */
let businessTimeZone: string | undefined

export function setBusinessTimeZone(timeZone: string | undefined): void {
  businessTimeZone = timeZone?.trim() || undefined
}

export function getBusinessTimeZone(): string | undefined {
  return businessTimeZone
}

/** Today in the business time zone (or the browser's when none is known) as YYYY-MM-DD. */
export function todayISO(timeZone: string | undefined = businessTimeZone): string {
  const now = new Date()
  if (timeZone) {
    try {
      const parts = new Intl.DateTimeFormat('en-US', { timeZone, year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(now)
      const part = (type: Intl.DateTimeFormatPartTypes) => parts.find((p) => p.type === type)?.value ?? ''
      const y = part('year')
      const m = part('month')
      const d = part('day')
      if (y && m && d) return `${y}-${m}-${d}`
    } catch {
      // An unknown zone falls back to the browser's; the server validates ZEROSTACK_BUSINESS_TZ.
    }
  }
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`
}

export function addYearISO(ymd: string): string {
  const [y, m, d] = ymd.split('-').map(Number)
  if (!y || !m || !d) return ymd
  const day = m === 2 && d === 29 && new Date(Date.UTC(y + 1, 1, 29)).getUTCMonth() !== 1 ? 28 : d
  return `${y + 1}-${String(m).padStart(2, '0')}-${String(day).padStart(2, '0')}`
}

/** The moment a restore point was made; its ID is a UTC time (20261218T030000Z). */
export function snapshotTime(id: string): string {
  return id.replace(/^(\d{4})(\d\d)(\d\d)T(\d\d)(\d\d)(\d\d)Z$/, '$1-$2-$3T$4:$5:$6Z')
}
