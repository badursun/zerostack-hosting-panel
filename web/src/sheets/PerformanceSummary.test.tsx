import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { PerformanceAnalysis } from '@/api/types'
import { TooltipProvider } from '@/components/ui/tooltip'
import { I18nProvider } from '@/i18n/provider'
import { formatBytes, formatDateTime } from '@/lib/format'
import { PerformanceSummary } from './PerformanceSummary'

const analysis: PerformanceAnalysis = {
  files: 12,
  source_bytes: 5 * 1024 * 1024,
  transfer_bytes: 1024 * 1024,
  savings_bytes: 4 * 1024 * 1024,
  immutable_files: 2,
  revalidate_files: 10,
  compressible_without_derivatives: [],
  unfingerprinted_assets: [],
  large_files: [],
  large_images: [],
  oversized_images: [],
  missing_references: [],
  missing_charset: [],
  mixed_content: [],
  absolute_links: [],
  asp_links: [],
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      new Response(
        JSON.stringify({
          analysis: { analyzed_at: 1_766_000_000_000, result: analysis },
          optimization: {
            optimized_at: 1_766_000_000_000,
            result: {
              generation: 4,
              files: 12,
              brotli_quality: 11,
              before_transfer_bytes: 2 * 1024 * 1024,
              after_transfer_bytes: 1024 * 1024,
              savings_bytes: 1024 * 1024,
              fingerprint: 'abc',
              derivatized_files: 9,
            },
          },
          loadtest: null,
          pending: { analyze: false, optimize: false, loadtest: false },
        }),
        { headers: { 'Content-Type': 'application/json' } },
      ),
    ),
  )
})
afterEach(() => vi.unstubAllGlobals())

it('shows the last analysis and optimize saving, and opens the sheet', async () => {
  const onOpen = vi.fn()
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <TooltipProvider>
          <PerformanceSummary siteId="s_1" onOpen={onOpen} />
        </TooltipProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  // One live value on the cell; the analysis is its description (the tooltip), not a second line.
  expect(await screen.findByText(`${formatBytes('en', 1024 * 1024)} saved`)).toBeInTheDocument()
  const button = screen.getByRole('button', { name: /^Performance & optimization/ })
  expect(button).toHaveAccessibleDescription(
    `Analyzed ${formatDateTime('en', 1_766_000_000_000)} · Optimize saved ${formatBytes('en', 1024 * 1024)}`,
  )
  expect(screen.queryByText(/fingerprint|derivative/i)).toBeNull()
  fireEvent.click(button)
  expect(onOpen).toHaveBeenCalled()
})
