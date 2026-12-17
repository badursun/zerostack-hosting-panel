import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from './App'
import { SessionProvider } from './auth/session'
import { I18nProvider } from './i18n/provider'

type Handler = (init: RequestInit | undefined) => { status: number; body: unknown }
let routes: Record<string, Handler>
let calls: { key: string; init: RequestInit | undefined }[]

beforeEach(() => {
  localStorage.clear()
  localStorage.setItem('zerostack.language', 'en')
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

function renderApp() {
  render(
    <I18nProvider>
      <SessionProvider>
        <App />
      </SessionProvider>
    </I18nProvider>,
  )
}

describe('authentication screens', () => {
  it('signs in, sends the CSRF token on logout and switches language', async () => {
    routes = {
      'GET /api/session': () => ({ status: 200, body: { authenticated: false } }),
      'POST /api/session': (init) => {
        const { password } = JSON.parse(String(init?.body))
        return password === 'right password!'
          ? { status: 200, body: { authenticated: true, username: 'admin', csrf_token: 'tok123' } }
          : { status: 401, body: { error: { code: 'auth.invalid_credentials' } } }
      },
      'DELETE /api/session': () => ({ status: 200, body: { authenticated: false } }),
    }
    renderApp()
    fireEvent.change(await screen.findByLabelText('Username'), { target: { value: 'admin' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'wrong' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong username or password.')

    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'right password!' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByText('Signed in as admin')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Türkçe' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Çıkış yap' }))
    await waitFor(() => expect(calls.some((c) => c.key === 'DELETE /api/session')).toBe(true))
    const logout = calls.find((c) => c.key === 'DELETE /api/session')
    const headers = logout?.init?.headers as Record<string, string> | undefined
    expect(headers?.['X-CSRF-Token']).toBe('tok123')
    expect(await screen.findByRole('button', { name: 'Giriş yap' })).toBeInTheDocument()
  })

  it('shows the setup form on a fresh installation and a pluralized lockout message', async () => {
    routes = {
      'GET /api/session': () => ({ status: 200, body: { authenticated: false, setup_required: true } }),
      'POST /api/setup': () => ({ status: 403, body: { error: { code: 'setup.invalid_token' } } }),
    }
    renderApp()
    expect(await screen.findByRole('heading', { name: 'Create the administrator' })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Setup token'), { target: { value: 'x' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'long enough pw' } })
    fireEvent.change(screen.getByLabelText('Repeat password'), { target: { value: 'different pw!!' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('The passwords do not match.')
    fireEvent.change(screen.getByLabelText('Repeat password'), { target: { value: 'long enough pw' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create administrator' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('setup token is wrong')
  })
})
