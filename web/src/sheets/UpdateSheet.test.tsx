import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import { I18nProvider } from '@/i18n/provider'
import { updateInfo, updateRelease } from '@/test/update-fixtures'
import { ToastProvider } from '@/ui/toast'
import { UpdateSheet } from './UpdateSheet'

type Handler = (method: string, path: string, body: Record<string, unknown>) => Response | Promise<Response>
let handler: Handler

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string, init?: RequestInit) => {
      const url = new URL(input, 'http://localhost')
      const method = init?.method ?? 'GET'
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : {}
      return handler(method, url.pathname, body)
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderSheet(target = 'v0.2.0') {
  const onClose = vi.fn()
  const onUpdated = vi.fn()
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <SheetStackProvider>
            <UpdateSheet open onClose={onClose} onUpdated={onUpdated} from="v0.1.0" target={target} pollMs={5} timeoutMs={2000} />
          </SheetStackProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  return { onClose, onUpdated }
}

it('asks for the password, follows the update through restart, and reports the result', async () => {
  let polls = 0
  let healthCalls = 0
  let healthOk = false
  let releaseHealth!: () => void
  const healthGate = new Promise<void>((resolve) => {
    releaseHealth = resolve
  })
  const applyCalls: Record<string, unknown>[] = []
  const running = updateInfo({ available: true, available_reason: '', job: { id: 7, state: 'running', version: 'v0.2.0', error: '' } })
  const done = updateInfo({ available: true, available_reason: '', job: { id: 7, state: 'done', version: 'v0.2.0', error: '' } })
  const final = updateInfo({
    version: 'v0.2.0',
    available: false,
    available_reason: 'update.not_newer',
    job: { id: 7, state: 'done', version: 'v0.2.0', error: '' },
  })
  handler = async (method, path, body) => {
    if (method === 'POST' && path === '/api/update/apply') {
      applyCalls.push(body)
      if (applyCalls.length === 1) return json({ error: { code: 'update.invalid_password' } }, 422)
      return json({ job_id: 7, version: 'v0.2.0' }, 202)
    }
    if (method === 'GET' && path === '/api/update') {
      if (healthOk) return json(final)
      polls++
      if (polls === 1) return json(running)
      if (polls === 2) return json(done)
      return json({ error: { code: 'internal' } }, 503)
    }
    if (method === 'GET' && path === '/api/health') {
      healthCalls++
      await healthGate
      healthOk = true
      return json({ status: 'ok', version: 'v0.2.0' })
    }
    return new Response('{}', { status: 404 })
  }
  const { onClose, onUpdated } = renderSheet()
  const sheet = await screen.findByRole('dialog', { name: 'Update to v0.2.0' })
  expect(within(sheet).getByText('Update to v0.2.0?')).toBeInTheDocument()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Continue' }))

  const input = within(sheet).getByLabelText('Your password')
  fireEvent.change(input, { target: { value: 'wrong' } })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Start update' }))
  expect(await within(sheet).findByText('The password is wrong.')).toBeInTheDocument()
  expect(applyCalls[0]).toEqual({ password: 'wrong', version: 'v0.2.0' })

  fireEvent.change(input, { target: { value: 'correct password' } })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Start update' }))
  expect(await within(sheet).findByText('Waiting for the panel to come back…')).toBeInTheDocument()
  const log = within(sheet).getByRole('log', { name: 'Update progress' })
  for (const line of [
    'Update started for v0.2.0',
    'Downloading, checking and preparing v0.2.0…',
    'v0.2.0 is installed; waiting for the restart.',
    'Panel restarting; sites stay online.',
  ]) {
    expect(within(log).getByText(line)).toBeInTheDocument()
  }
  expect(applyCalls[1]).toEqual({ password: 'correct password', version: 'v0.2.0' })
  expect(polls).toBeGreaterThanOrEqual(3)
  releaseHealth()
  expect(await within(sheet).findByText('The panel is now running v0.2.0.')).toBeInTheDocument()
  expect(within(sheet).getByText('Sites stayed online.')).toBeInTheDocument()
  expect(screen.getByRole('status')).toHaveTextContent('Update installed. The panel is running v0.2.0.')
  expect(healthCalls).toBe(1)

  // The browser still runs the old version's code: closing loads the new panel.
  expect(onUpdated).not.toHaveBeenCalled()
  fireEvent.click(within(sheet).getByRole('button', { name: 'Done' }))
  expect(onClose).toHaveBeenCalled()
  expect(onUpdated).toHaveBeenCalledTimes(1)
})

it('asks again with the new version when the release changed', async () => {
  const applyCalls: Record<string, unknown>[] = []
  const fresh = updateInfo({
    available: true,
    available_reason: '',
    release: updateRelease({ version: 'v0.3.0', min_updatable_from: 'v0.1.0' }),
  })
  handler = (method, path, body) => {
    if (method === 'POST' && path === '/api/update/apply') {
      applyCalls.push(body)
      return json({ error: { code: 'update.release_changed', params: { version: 'v0.3.0' } } }, 409)
    }
    if (method === 'GET' && path === '/api/update') return json(fresh)
    return new Response('{}', { status: 404 })
  }
  renderSheet()
  let sheet = await screen.findByRole('dialog', { name: 'Update to v0.2.0' })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Continue' }))
  fireEvent.change(within(sheet).getByLabelText('Your password'), { target: { value: 'pw' } })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Start update' }))

  expect(await screen.findByText('Another version is available: v0.3.0. Check what will change and confirm again.')).toBeInTheDocument()
  sheet = screen.getByRole('dialog', { name: 'Update to v0.3.0' })
  expect(within(sheet).getByText('Version v0.1.0 → v0.3.0')).toBeInTheDocument()
  expect(applyCalls[0]).toEqual({ password: 'pw', version: 'v0.2.0' })

  fireEvent.click(within(sheet).getByRole('button', { name: 'Continue' }))
  fireEvent.change(within(sheet).getByLabelText('Your password'), { target: { value: 'pw2' } })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Start update' }))
  await waitFor(() => expect(applyCalls).toHaveLength(2))
  expect(applyCalls[1]).toEqual({ password: 'pw2', version: 'v0.3.0' })
})

it('reports when the old version came back after an interruption', async () => {
  let applied = false
  handler = (method, path) => {
    if (method === 'POST' && path === '/api/update/apply') {
      applied = true
      return json({ job_id: 9, version: 'v0.2.0' }, 202)
    }
    if (method === 'GET' && path === '/api/update') {
      return json(
        updateInfo({
          version: 'v0.1.0',
          available: false,
          available_reason: 'update.blocked',
          job: { id: 9, state: applied ? 'failed' : 'running', version: 'v0.2.0', error: applied ? 'update.interrupted' : '' },
        }),
      )
    }
    return new Response('{}', { status: 404 })
  }
  const { onClose, onUpdated } = renderSheet()
  const sheet = await screen.findByRole('dialog', { name: 'Update to v0.2.0' })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Continue' }))
  fireEvent.change(within(sheet).getByLabelText('Your password'), { target: { value: 'pw' } })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Start update' }))
  expect(await within(sheet).findByText('The update did not finish.')).toBeInTheDocument()
  expect(within(sheet).getByText('The previous version v0.1.0 is running again; sites stayed online.')).toBeInTheDocument()
  expect(screen.getByRole('alert')).toHaveTextContent('The update did not finish.')
  fireEvent.click(within(sheet).getByRole('button', { name: 'Done' }))
  expect(onClose).toHaveBeenCalled()
  expect(onUpdated).not.toHaveBeenCalled()
})

it('does not call it done while the new version may still be taken back', async () => {
  let back = false
  handler = (method, path) => {
    if (method === 'POST' && path === '/api/update/apply') return json({ job_id: 9, version: 'v0.2.0' }, 202)
    if (method === 'GET' && path === '/api/update') {
      return json(
        back
          ? updateInfo({ version: 'v0.1.0', blocked: ['v0.2.0'], job: { id: 9, state: 'failed', version: 'v0.2.0', error: 'update.interrupted' } })
          : updateInfo({ version: 'v0.2.0', trial: true, job: { id: 9, state: 'done', version: 'v0.2.0', error: '' } }),
      )
    }
    return new Response('{}', { status: 404 })
  }
  renderSheet()
  const sheet = await screen.findByRole('dialog', { name: 'Update to v0.2.0' })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Continue' }))
  fireEvent.change(within(sheet).getByLabelText('Your password'), { target: { value: 'pw' } })
  fireEvent.click(within(sheet).getByRole('button', { name: 'Start update' }))
  expect(await within(sheet).findByText('Checking that v0.2.0 works…')).toBeInTheDocument()
  expect(within(sheet).queryByText('The panel is now running v0.2.0.')).not.toBeInTheDocument()
  back = true
  expect(await within(sheet).findByText('The previous version v0.1.0 is running again; sites stayed online.')).toBeInTheDocument()
})
