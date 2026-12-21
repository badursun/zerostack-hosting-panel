import { afterEach, describe, expect, it, vi } from 'vitest'
import { getBusinessTimeZone, setBusinessTimeZone, todayISO } from './format'

afterEach(() => {
  vi.useRealTimers()
  setBusinessTimeZone(undefined)
})

describe('business calendar day', () => {
  it('turns over at midnight in the business time zone, not the browser zone', () => {
    vi.useFakeTimers({ toFake: ['Date'] })

    // 23:59 in Istanbul; it is already the next day in Kiritimati (+14) and still the same day in UTC.
    vi.setSystemTime(new Date('2026-12-21T20:59:00Z'))
    expect(todayISO('Europe/Istanbul')).toBe('2026-12-21')
    expect(todayISO('UTC')).toBe('2026-12-21')
    expect(todayISO('Pacific/Kiritimati')).toBe('2026-12-22')

    // 00:01 in Istanbul; Los Angeles (-8) and UTC are still on the previous day.
    vi.setSystemTime(new Date('2026-12-21T21:01:00Z'))
    expect(todayISO('Europe/Istanbul')).toBe('2026-12-22')
    expect(todayISO('UTC')).toBe('2026-12-21')
    expect(todayISO('America/Los_Angeles')).toBe('2026-12-21')
  })

  it('uses the time zone set from the session by default', () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-22T00:30:00Z')) // UTC and Istanbul are already 22 Dec; Honolulu is 21 Dec
    setBusinessTimeZone('Pacific/Honolulu')
    expect(getBusinessTimeZone()).toBe('Pacific/Honolulu')
    expect(todayISO()).toBe('2026-12-21')
  })
})
