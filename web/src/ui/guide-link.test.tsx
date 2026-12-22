import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { I18nProvider } from '@/i18n/provider'
import { GuideLink } from './guide-link'

function show(version: string, guide: 'contact-form' | 'resend' | 'smtp' | 'cloudflare-token' | 'r2-backups' = 'resend') {
  const fetched: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string | URL | Request) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      fetched.push(url)
      return new Response(JSON.stringify({ version }), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }),
  )
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <GuideLink guide={guide} />
      </QueryClientProvider>
    </I18nProvider>,
  )
  return { fetched }
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
})
afterEach(() => vi.unstubAllGlobals())

it('links to the running release tag in a new tab without fetching the guide', async () => {
  const { fetched } = show('v0.2.0')
  const link = screen.getByRole('link', { name: 'Resend guide, opens in a new tab' })
  await waitFor(() =>
    expect(link).toHaveAttribute(
      'href',
      'https://github.com/badursun/zerostack-hosting-panel/blob/v0.2.0/deploy/guides/resend.md',
    ),
  )
  expect(link).toHaveAttribute('target', '_blank')
  expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  // The panel only asks its own server for the version; no guide or external address is requested before a click.
  expect(fetched.length).toBeGreaterThan(0)
  for (const url of fetched) {
    expect(url).toBe('/api/system')
  }
})

it('uses the Turkish guide and wording in Turkish', async () => {
  localStorage.setItem('zerostack.language', 'tr')
  show('v0.2.0', 'cloudflare-token')
  const link = await screen.findByRole('link', { name: 'Cloudflare API token rehberi, yeni sekmede açılır' })
  await waitFor(() =>
    expect(link).toHaveAttribute(
      'href',
      'https://github.com/badursun/zerostack-hosting-panel/blob/v0.2.0/deploy/guides/cloudflare-token.tr.md',
    ),
  )
})

it('links to develop on a development build', async () => {
  show('edge-abc123', 'r2-backups')
  const link = screen.getByRole('link', { name: 'R2 backups guide, opens in a new tab' })
  await waitFor(() =>
    expect(link).toHaveAttribute(
      'href',
      'https://github.com/badursun/zerostack-hosting-panel/blob/develop/deploy/guides/r2-backups.md',
    ),
  )
})

it('gives the contact form guide a contextual accessible name', async () => {
  show('v0.2.0', 'contact-form')
  const link = screen.getByRole('link', { name: 'Contact form guide, opens in a new tab' })
  expect(link).toHaveTextContent('Guide')
  await waitFor(() =>
    expect(link).toHaveAttribute(
      'href',
      'https://github.com/badursun/zerostack-hosting-panel/blob/v0.2.0/deploy/guides/contact-form.md',
    ),
  )
})
