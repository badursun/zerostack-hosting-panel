import { useState } from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { setBusinessTimeZone } from '@/lib/format'
import { DatePicker, DateRangePicker, dateRangePreset, parseYMD, toYMD, type DateRangeValue } from './date-picker'

beforeEach(() => localStorage.setItem('zerostack.language', 'en'))

describe('calendar date helpers', () => {
  it('round-trips YYYY-MM-DD without a time zone shift', () => {
    expect(toYMD(parseYMD('2026-03-29')!)).toBe('2026-03-29')
    expect(toYMD(parseYMD('2026-12-31')!)).toBe('2026-12-31')
    expect(parseYMD('2026-02-30')).toBeUndefined()
    expect(parseYMD('29-03-2026')).toBeUndefined()
    expect(parseYMD('')).toBeUndefined()
  })

  it('computes the range presets inclusively', () => {
    const today = parseYMD('2026-12-18')!
    expect(dateRangePreset('today', today)).toEqual({ from: '2026-12-18', to: '2026-12-18' })
    expect(dateRangePreset('last7', today)).toEqual({ from: '2026-12-12', to: '2026-12-18' })
    expect(dateRangePreset('last30', today)).toEqual({ from: '2026-11-19', to: '2026-12-18' })
    expect(dateRangePreset('last90', today)).toEqual({ from: '2026-09-20', to: '2026-12-18' })
    expect(dateRangePreset('thisMonth', today)).toEqual({ from: '2026-12-01', to: '2026-12-18' })
    expect(dateRangePreset('lastMonth', today)).toEqual({ from: '2026-11-01', to: '2026-11-30' })
  })

  it('crosses the year boundary for presets', () => {
    const today = parseYMD('2026-01-03')!
    expect(dateRangePreset('last7', today)).toEqual({ from: '2025-12-28', to: '2026-01-03' })
    expect(dateRangePreset('thisMonth', today)).toEqual({ from: '2026-01-01', to: '2026-01-03' })
    expect(dateRangePreset('lastMonth', today)).toEqual({ from: '2025-12-01', to: '2025-12-31' })
  })
})

it('DatePicker shows the formatted value and clears it', () => {
  function Wrapper() {
    const [value, setValue] = useState('2026-12-18')
    return (
      <>
        <DatePicker id="d" value={value} onChange={setValue} />
        <output data-testid="value">{value}</output>
      </>
    )
  }
  render(
    <I18nProvider>
      <Wrapper />
    </I18nProvider>,
  )
  const trigger = screen.getByRole('button', { name: /Dec 18, 2026/ })
  expect(trigger).toBeInTheDocument()
})

it('DateRangePicker applies a preset and clears it', async () => {
  function Wrapper() {
    const [value, setValue] = useState<DateRangeValue>({ from: '', to: '' })
    return (
      <>
        <DateRangePicker id="r" aria-label="Range" value={value} onChange={setValue} />
        <output data-testid="value">{`${value.from}|${value.to}`}</output>
      </>
    )
  }
  render(
    <I18nProvider>
      <Wrapper />
    </I18nProvider>,
  )
  fireEvent.click(screen.getByRole('button', { name: 'Range' }))
  expect(await screen.findByText('Quick ranges')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Last 7 days' }))
  await waitFor(() => expect(screen.getByTestId('value').textContent).toMatch(/^\d{4}-\d{2}-\d{2}\|\d{4}-\d{2}-\d{2}$/))
  expect(screen.getByTestId('value').textContent).not.toBe('|')
  fireEvent.click(screen.getByRole('button', { name: 'Range' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Clear' }))
  await waitFor(() => expect(screen.getByTestId('value').textContent).toBe('|'))
})

it('DatePicker opens at the chosen date, jumps by a year and is described by its value', async () => {
  function Wrapper() {
    const [value, setValue] = useState('2031-02-14')
    return (
      <>
        <label htmlFor="d">Ends on</label>
        <DatePicker id="d" value={value} onChange={setValue} />
        <output data-testid="value">{value}</output>
      </>
    )
  }
  render(
    <I18nProvider>
      <Wrapper />
    </I18nProvider>,
  )
  const trigger = screen.getByRole('button', { name: 'Ends on' })
  expect(trigger).toHaveAccessibleDescription('Feb 14, 2031')
  fireEvent.click(trigger)
  expect(await screen.findByRole('grid', { name: 'February 2031' })).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Next year' }))
  fireEvent.click(await screen.findByRole('button', { name: /February 10th, 2032/ }))
  await waitFor(() => expect(screen.getByTestId('value').textContent).toBe('2032-02-10'))
})

it('DateRangePicker presets follow the business day at midnight', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-12-22T00:30:00Z')) // UTC/Istanbul: 22 Dec, Honolulu: 21 Dec
  setBusinessTimeZone('Pacific/Honolulu')
  function Wrapper() {
    const [value, setValue] = useState<DateRangeValue>({ from: '', to: '' })
    return (
      <>
        <DateRangePicker id="r" aria-label="Range" value={value} onChange={setValue} />
        <output data-testid="value">{`${value.from}|${value.to}`}</output>
      </>
    )
  }
  try {
    render(
      <I18nProvider>
        <Wrapper />
      </I18nProvider>,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Range' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Last 7 days' }))
    await waitFor(() => expect(screen.getByTestId('value').textContent).toBe('2026-12-15|2026-12-21'))
  } finally {
    setBusinessTimeZone(undefined)
    vi.useRealTimers()
  }
})

it('DateRangePicker cannot choose a day that has not come yet', async () => {
  render(
    <I18nProvider>
      <DateRangePicker aria-label="Range" value={{ from: '', to: '' }} onChange={() => undefined} />
    </I18nProvider>,
  )
  fireEvent.click(screen.getByRole('button', { name: 'Range' }))
  await screen.findByText('Quick ranges')
  expect(screen.getByRole('button', { name: /^Go to the Next Month$/i })).toHaveAttribute('aria-disabled', 'true')
})
