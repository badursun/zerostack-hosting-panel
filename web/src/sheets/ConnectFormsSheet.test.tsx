import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SheetStackProvider } from '@/components/sheets'
import { resetLayerStack } from '@/components/sheets/layer-stack'
import type { FormsPlan, FoundForm, Site } from '@/api/types'
import { I18nProvider } from '@/i18n/provider'
import { ToastProvider } from '@/ui/toast'
import { ConnectFormsSheet } from './ConnectFormsSheet'

const form = (patch: Partial<FoundForm>): FoundForm => ({
  path: '/contact.html', index: 0, line: 12, state: 'broken', target: 'send.asp', fields: ['name', 'message'], suggested: false, before: '<form action="send.asp">', after: '<form data-zerostack-form>', ...patch,
})
const plan: FormsPlan = {
  generation: 4,
  forms: [
    form({ suggested: true }),
    form({ path: '/search.html', target: 'find.asp' }),
    form({ path: '/login.html', reason: 'password', after: '' }),
    form({ path: '/done.html', state: 'connected', after: '' }),
  ],
}
let posted: unknown
let answer: () => Response
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

beforeEach(() => {
  localStorage.setItem('zerostack.language', 'en')
  resetLayerStack()
  posted = undefined
  answer = () => json({ connected: 2 })
  vi.stubGlobal('fetch', vi.fn(async (_: string, init?: RequestInit) => {
    if ((init?.method ?? 'GET') === 'GET') return json(plan)
    posted = JSON.parse(String(init?.body))
    return answer()
  }))
})
afterEach(() => vi.unstubAllGlobals())

function show() {
  const onClose = vi.fn()
  render(
    <I18nProvider>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider>
          <SheetStackProvider>
            <ConnectFormsSheet site={{ id: 's_1' } as Site} open onClose={onClose} />
          </SheetStackProvider>
        </ToastProvider>
      </QueryClientProvider>
    </I18nProvider>,
  )
  return onClose
}

it('chooses broken contact forms only, shows the change and connects what was chosen', async () => {
  const onClose = show()
  const sheet = within(await screen.findByRole('dialog', { name: 'Connect forms' }))
  expect(await sheet.findByRole('button', { name: 'Connect 1 form' })).toBeEnabled()
  expect(sheet.getByRole('link', { name: 'Contact form guide, opens in a new tab' })).toBeInTheDocument()
  expect(sheet.getByRole('checkbox', { name: /contact\.html/ })).toBeChecked()
  expect(sheet.getByRole('checkbox', { name: /login\.html.*password/ })).toBeDisabled()
  expect(sheet.getByRole('checkbox', { name: /done\.html.*Connected/ })).toBeDisabled()
  fireEvent.click(sheet.getByRole('button', { name: /contact\.html/ }))
  expect(sheet.getByText('Now: <form action="send.asp">')).toBeInTheDocument()
  expect(sheet.getByText('Then: <form data-zerostack-form>')).toBeInTheDocument()
  expect(posted).toBeUndefined()
  fireEvent.click(sheet.getByRole('checkbox', { name: /search\.html/ }))
  fireEvent.click(sheet.getByRole('button', { name: 'Connect 2 forms' }))
  await waitFor(() => expect(onClose).toHaveBeenCalled())
  expect(posted).toEqual({ generation: 4, forms: [{ path: '/contact.html', index: 0 }, { path: '/search.html', index: 0 }] })
  expect(await screen.findByText('2 forms connected.')).toBeInTheDocument()
})

it('stays open and looks again when the site changed meanwhile', async () => {
  answer = () => json({ error: { code: 'site.conflict' } }, 409)
  const onClose = show()
  fireEvent.click(await screen.findByRole('button', { name: 'Connect 1 form' }))
  expect(await screen.findByText('The site changed meanwhile. Try again.')).toBeInTheDocument()
  expect(await screen.findByRole('button', { name: 'Connect 1 form' })).toBeEnabled()
  expect(onClose).not.toHaveBeenCalled()
})
