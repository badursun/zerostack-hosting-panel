import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from './App'
import { SessionProvider } from './auth/session'
import { SheetStackProvider } from './components/sheets'
import { TooltipProvider } from './components/ui/tooltip'
import { resetLayerStack } from './components/sheets/layer-stack'
import { I18nProvider } from './i18n/provider'
import { ThemeProvider } from './theme/provider'
import { ToastProvider } from './ui/toast'

type Handler = (init: RequestInit | undefined) => { status: number; body: unknown }
let routes: Record<string, Handler>
let calls: { key: string; init: RequestInit | undefined }[]

const site = {
  id: 's_1', name: 'Alpha', state: 'active', opens_on: '2026-01-01', expires_on: '2026-12-20', renewal: 'due_soon', days_left: 3,
  generation: 1, created_at: 1, updated_at: 1,
  domains: [{ name: 'alpha.example.com', display: 'alpha.example.com', primary: true, redirect: false, proxy_state: 'applied', tls_state: 'ready' }],
}

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init?: RequestInit) => {
      const key = `${init?.method ?? 'GET'} ${path}`
      calls.push({ key, init })
      const handler = routes[key]
      const { status, body } = handler ? handler(init) : { status: 404, body: { error: { code: 'request.not_found' } } }
      return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
    }),
  )
})
afterEach(() => vi.unstubAllGlobals())

function renderApp(path = '/') {
  render(
    <ThemeProvider>
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[path]}>
          <SessionProvider>
            <ToastProvider>
              <TooltipProvider>
                <SheetStackProvider>
                  <App />
                </SheetStackProvider>
              </TooltipProvider>
            </ToastProvider>
          </SessionProvider>
        </MemoryRouter>
      </QueryClientProvider>
    </I18nProvider>
    </ThemeProvider>,
  )
}

describe('panel', () => {
  it('signs in, lists sites, opens a site sheet and signs out with the CSRF token', async () => {
    routes = {
      'GET /api/session': () => ({ status: 200, body: { authenticated: false } }),
      'POST /api/session': (init) => {
        const { password } = JSON.parse(String(init?.body))
        return password === 'right password!'
          ? { status: 200, body: { authenticated: true, username: 'admin', csrf_token: 'tok123' } }
          : { status: 401, body: { error: { code: 'auth.invalid_credentials' } } }
      },
      'GET /api/sites': () => ({ status: 200, body: { sites: [site] } }),
      'GET /api/sites/s_1': () => ({ status: 200, body: { site } }),
      'DELETE /api/session': () => ({ status: 200, body: { authenticated: false } }),
    }
    renderApp('/sites')
    fireEvent.change(await screen.findByLabelText('Username'), { target: { value: 'admin' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'wrong' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong username or password.')

    // Switch the language on the sign-in screen; it stays for the panel.
    fireEvent.click(screen.getByRole('button', { name: 'Türkçe' }))
    fireEvent.change(await screen.findByLabelText('Parola'), { target: { value: 'right password!' } })
    fireEvent.click(screen.getByRole('button', { name: 'Giriş yap' }))
    expect(await screen.findByRole('heading', { name: 'Siteler' })).toBeInTheDocument()
    expect((await screen.findAllByText('3 gün kaldı')).length).toBeGreaterThan(0)

    fireEvent.click(screen.getAllByRole('button', { name: /Alpha/ })[0]!)
    const sheet = await screen.findByRole('dialog', { name: 'Alpha' })
    // The site's state and its domain's state are different words, side by side.
    expect(within(sheet).getAllByText('Yayında')).toHaveLength(1)
    expect(within(sheet).getAllByText('Hazır')).toHaveLength(1)
    fireEvent.keyDown(window, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Alpha' })).toBeNull())

    // Sign out from the account menu.
    fireEvent.pointerDown(screen.getByRole('button', { name: 'Hesap menüsü' }), { button: 0, ctrlKey: false })
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Çıkış yap' }))
    await waitFor(() => expect(calls.some((c) => c.key === 'DELETE /api/session')).toBe(true))
    const headers = calls.find((c) => c.key === 'DELETE /api/session')?.init?.headers as Record<string, string> | undefined
    expect(headers?.['X-CSRF-Token']).toBe('tok123')
    expect(await screen.findByRole('button', { name: 'Giriş yap' })).toBeInTheDocument()
  })

  it('shows the setup form on a fresh installation', async () => {
    routes = {
      'GET /api/session': () => ({ status: 200, body: { authenticated: false, setup_required: true } }),
      'POST /api/setup': () => ({ status: 403, body: { error: { code: 'setup.invalid_token' } } }),
    }
    renderApp()
    expect(await screen.findByRole('heading', { name: 'Create the administrator' })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('One-time code'), { target: { value: 'x' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'long enough pw' } })
    fireEvent.change(screen.getByLabelText('Repeat password'), { target: { value: 'different pw!!' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('The passwords do not match.')
    fireEvent.change(screen.getByLabelText('Repeat password'), { target: { value: 'long enough pw' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('one-time code is wrong')
    const setup = calls.filter((c) => c.key === 'POST /api/setup').at(-1)
    expect(JSON.parse(String(setup?.init?.body)).language).toBe('en')
  })

  it('sends the panel language with the setup request', async () => {
    routes = {
      'GET /api/session': () => ({ status: 200, body: { authenticated: false, setup_required: true } }),
      'POST /api/setup': () => ({ status: 403, body: { error: { code: 'setup.invalid_token' } } }),
    }
    renderApp()
    expect(await screen.findByRole('heading', { name: 'Create the administrator' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Türkçe' }))
    fireEvent.change(await screen.findByLabelText('Tek kullanımlık kod'), { target: { value: 'code' } })
    fireEvent.change(screen.getByLabelText('Parola', { exact: true }), { target: { value: 'long enough pw' } })
    fireEvent.change(screen.getByLabelText('Parolayı tekrarlayın'), { target: { value: 'long enough pw' } })
    fireEvent.click(screen.getByRole('button', { name: 'Yöneticiyi oluştur' }))
    await waitFor(() => expect(calls.some((c) => c.key === 'POST /api/setup')).toBe(true))
    const setup = calls.filter((c) => c.key === 'POST /api/setup').at(-1)
    expect(JSON.parse(String(setup?.init?.body)).language).toBe('tr')
  })

  it('an expired session returns to the sign-in screen', async () => {
    routes = {
      'GET /api/session': () => ({ status: 200, body: { authenticated: true, username: 'admin', csrf_token: 't' } }),
      'GET /api/sites': () => ({ status: 401, body: { error: { code: 'auth.required' } } }),
    }
    renderApp()
    expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
  })

  it('file upload is a keyboard-focusable button that opens the file picker', async () => {
    routes = {
      'GET /api/session': () => ({ status: 200, body: { authenticated: true, username: 'admin', csrf_token: 't' } }),
      'GET /api/sites': () => ({ status: 200, body: { sites: [site] } }),
      'GET /api/sites/s_1': () => ({ status: 200, body: { site } }),
      'GET /api/sites/s_1/files': () => ({ status: 200, body: { files: [], dirs: [] } }),
    }
    renderApp('/?site=s_1&panel=files')
    const sheet = await screen.findByRole('dialog', { name: 'Files' })
    const uploadButton = await within(sheet).findByRole('button', { name: 'Upload' })
    expect(uploadButton.tagName).toBe('BUTTON')
    uploadButton.focus()
    expect(uploadButton).toHaveFocus()
    const picker = vi.spyOn(HTMLInputElement.prototype, 'click').mockImplementation(() => undefined)
    fireEvent.click(uploadButton)
    expect(picker).toHaveBeenCalledOnce()
    picker.mockRestore()
  })
})
