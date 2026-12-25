import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { UpdateInfo } from '@/api/types'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { I18nProvider } from '@/i18n/provider'
import { formatDateTime } from '@/lib/format'
import { ToastProvider } from '@/ui/toast'
import { AVAILABLE, updateInfo, updateRelease } from '@/test/update-fixtures'
import { updateImageCommand } from '@/lib/update'
import { UpdatePage } from './UpdatePage'

let info: UpdateInfo
let checkResult: UpdateInfo
let preResult: UpdateInfo
let calls: { method: string; path: string; body: unknown }[]

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  info = updateInfo()
  checkResult = AVAILABLE
  preResult = updateInfo({ prereleases: true })
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      const body = init?.body ? JSON.parse(String(init.body)) : undefined
      calls.push({ method, path: url.pathname, body })
      if (method === 'GET' && url.pathname === '/api/update') return json(info)
      if (method === 'POST' && url.pathname === '/api/update/check') return json(checkResult)
      if (method === 'PUT' && url.pathname === '/api/update/settings') {
        preResult = { ...preResult, prereleases: (body as { prereleases: boolean }).prereleases }
        return json(preResult)
      }
      return new Response('{}', { status: 404 })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderPage() {
  return render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <SheetStackProvider>
            <UpdatePage />
          </SheetStackProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
}

it('shows version, last check and a signed release with safe notes; opens the plan sheet', async () => {
  info = updateInfo({
    available: true,
    available_reason: '',
    release: updateRelease({
      changelog: ['## Release notes', '', 'Fixed **things** and [notes](https://example.com/notes).', '', '<script>alert(1)</script>'].join('\n'),
    }),
  })
  const { container } = renderPage()
  expect(await screen.findByText('v0.1.0')).toBeInTheDocument()
  expect(screen.getByText(formatDateTime('en', info.checked_at))).toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'New version v0.2.0' })).toBeInTheDocument()
  // A short summary on the page; the full notes in their own sheet.
  expect(screen.getByRole('link', { name: 'notes' })).toHaveAttribute('href', 'https://example.com/notes')
  expect(screen.queryByRole('heading', { name: 'Release notes' })).toBeNull()
  expect(screen.queryByText('<script>alert(1)</script>')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'What changes' }))
  const notes = await screen.findByRole('dialog', { name: 'What changes in v0.2.0' })
  expect(within(notes).getByRole('heading', { name: 'Release notes' })).toBeInTheDocument()
  expect(within(notes).getByText('<script>alert(1)</script>')).toBeInTheDocument()
  expect(container.querySelector('script')).toBeNull()
  expect(document.querySelector('script')).toBeNull()
  fireEvent.keyDown(document, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'What changes in v0.2.0' })).toBeNull())

  fireEvent.click(screen.getByRole('button', { name: /Update to v0\.2\.0/ }))
  const sheet = await screen.findByRole('dialog', { name: 'Update to v0.2.0' })
  expect(within(sheet).getByText('Update to v0.2.0?')).toBeInTheDocument()
  expect(within(sheet).getByText('Version v0.1.0 → v0.2.0')).toBeInTheDocument()
  expect(within(sheet).getByText('The database is backed up first.')).toBeInTheDocument()
  expect(within(sheet).getByText('The panel closes briefly.')).toBeInTheDocument()
  expect(within(sheet).getByText('Sites stay online.')).toBeInTheDocument()
  expect(within(sheet).getByText('If it fails, the old version is restored.')).toBeInTheDocument()
  expect(within(sheet).getByRole('button', { name: 'Continue' })).toBeInTheDocument()
})

it('shows only the versions after the installed one from a multi-section changelog', async () => {
  info = updateInfo({
    version: 'v0.1.0-rc.1',
    available: true,
    available_reason: '',
    release: updateRelease({
      version: 'v0.1.0-rc.3',
      changelog: [
        '## [0.1.0-rc.3]',
        '',
        '### Fixed',
        '- Latest fix',
        '',
        '## [0.1.0-rc.2]',
        '',
        '### Added',
        '- Earlier feature',
        '',
        '## [0.1.0-rc.1]',
        '',
        '### Added',
        '- Installed feature',
      ].join('\n'),
    }),
  })
  renderPage()
  expect(await screen.findByText('Latest fix')).toBeInTheDocument()
  expect(screen.getByText('Earlier feature')).toBeInTheDocument()
  expect(screen.queryByText('Installed feature')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: 'What changes' }))
  const notes = await screen.findByRole('dialog', { name: 'What changes in v0.1.0-rc.3' })
  expect(within(notes).getByText('Latest fix')).toBeInTheDocument()
  expect(within(notes).getByText('Earlier feature')).toBeInTheDocument()
  expect(within(notes).queryByText('Installed feature')).toBeNull()
})

it('checks now and saves the pre-release setting with feedback', async () => {
  info = updateInfo({ checked_at: 0, available: false, available_reason: '' })
  checkResult = updateInfo({ available: true, available_reason: '' })
  renderPage()
  expect(await screen.findByText('No update check has run yet.')).toBeInTheDocument()

  fireEvent.click(screen.getByRole('button', { name: 'Check now' }))
  expect(await screen.findByRole('heading', { name: 'New version v0.2.0' })).toBeInTheDocument()
  expect(screen.getByRole('status')).toHaveTextContent('Update available: v0.2.0.')
  expect(calls.some((c) => c.method === 'POST' && c.path === '/api/update/check')).toBe(true)

  const pre = screen.getByRole('checkbox', { name: /Include pre-releases/ })
  expect(pre).not.toBeChecked()
  fireEvent.click(pre)
  await waitFor(() => expect(pre).toBeChecked())
  expect(calls.find((c) => c.method === 'PUT' && c.path === '/api/update/settings')?.body).toEqual({ prereleases: true })
  expect(await screen.findByText('Saved.')).toBeInTheDocument()
})

it('image mode shows only the image update command', async () => {
  info = updateInfo({ mode: 'image', can_apply: false, available: true, available_reason: '' })
  renderPage()
  expect(await screen.findByText('Command on the server')).toBeInTheDocument()
  expect(screen.getByText(/TAG=v0\.2\.0/).textContent).toBe(updateImageCommand('v0.2.0'))
  expect(screen.queryByRole('button', { name: /Update to v0\.2\.0/ })).toBeNull()
  expect(screen.getByText((_, el) => el?.tagName === 'P' && el.textContent === 'Fixed things.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'What changes' })).toBeInTheDocument()
})

it('explains why updates are off without offering a check or install', async () => {
  info = updateInfo({ mode: 'off', supported: false, reason: 'update.disabled', can_apply: false, available: false, available_reason: '' })
  renderPage()
  expect(await screen.findByText('Updates are turned off on this installation.')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Check now' })).toBeNull()
  expect(screen.queryByRole('button', { name: /Update to/ })).toBeNull()
})

it('shows a failed check and no update', async () => {
  info = updateInfo({
    available: false,
    available_reason: '',
    check_error: 'update.signature_invalid',
    release: updateRelease(),
  })
  renderPage()
  expect(await screen.findByText('The update description is not signed by a trusted key.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Check now' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Update to/ })).toBeNull()
})

it('shows a transient message while an update channel is being replaced', async () => {
  info = updateInfo({ available: false, available_reason: '', check_error: 'update.channel_updating' })
  renderPage()
  expect(
    await screen.findByText('The update channel is being updated. Try again shortly.'),
  ).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Check now' })).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Update to/ })).toBeNull()
})

it('shows the image version when the running release was installed in-app', async () => {
  info = updateInfo({ version: 'v0.3.0', image_version: 'v0.1.0-rc.1' })
  renderPage()
  expect(await screen.findByText('v0.3.0')).toBeInTheDocument()
  expect(screen.getByText('Image version')).toBeInTheDocument()
  expect(screen.getByText('v0.1.0-rc.1')).toBeInTheDocument()
  const notice = screen.getByText(/The container image is still v0.1.0-rc.1/).closest('[data-kind]') as HTMLElement
  expect(notice).toHaveAttribute('data-kind', 'info')
  expect(within(notice).getByText(/Sites are not affected/)).toBeInTheDocument()
  expect(within(notice).getByText(/TAG=v0\.3\.0/).textContent).toBe(updateImageCommand('v0.3.0'))
  expect(within(notice).getByRole('link', { name: 'How to fix' })).toHaveAttribute(
    'href',
    'https://github.com/badursun/zerostack-hosting-panel/blob/main/deploy/TROUBLESHOOTING.md#image-still-old',
  )
})

it('links the Turkish troubleshooting page in Turkish', async () => {
  localStorage.setItem('zerostack.language', 'tr')
  info = updateInfo({ version: 'v0.3.0', image_version: 'v0.1.0-rc.1' })
  renderPage()
  expect(await screen.findByRole('link', { name: 'Nasıl düzeltilir' })).toHaveAttribute(
    'href',
    'https://github.com/badursun/zerostack-hosting-panel/blob/main/deploy/TROUBLESHOOTING.tr.md#image-still-old',
  )
})

it('shows no image notice when the image runs the same release', async () => {
  renderPage()
  expect(await screen.findByText('v0.1.0')).toBeInTheDocument()
  expect(screen.queryByText(/The container image is still/)).toBeNull()
  expect(screen.queryByRole('link', { name: 'How to fix' })).toBeNull()
})

it('explains when the selected update channel has no published release yet', async () => {
  info = updateInfo({ available: false, available_reason: '', check_error: 'update.no_release' })
  renderPage()
  expect(
    await screen.findByText('No release has been published on this update channel yet.'),
  ).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Update to/ })).toBeNull()
})

it('shows why a release is not offered and the last failed job', async () => {
  info = updateInfo({
    available: false,
    available_reason: 'update.blocked',
    release: updateRelease(),
    job: { id: 4, state: 'failed', version: 'v0.2.0', error: 'update.selfcheck_failed' },
  })
  renderPage()
  expect(
    await screen.findByText('Version v0.2.0 did not start before and is not offered again. Wait for a newer release.'),
  ).toBeInTheDocument()
  expect(
    screen.getByText('The last update to v0.2.0 failed: The new version did not pass its checks. Nothing was changed.'),
  ).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Update to/ })).toBeNull()
})
