import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setCsrfToken } from './client'
import { uploadForm, waitUploadSettled } from './upload'

type Input = { lengthComputable: boolean; loaded: number; total: number }

class FakeXHR {
  static instances: FakeXHR[] = []
  upload = {
    onprogress: null as ((e: Input) => void) | null,
    onload: null as (() => void) | null,
  }
  onerror: (() => void) | null = null
  onabort: (() => void) | null = null
  onload: (() => void) | null = null
  withCredentials = false
  status = 0
  responseText = ''
  headers: Record<string, string> = {}

  constructor() {
    FakeXHR.instances.push(this)
  }

  open() {}
  setRequestHeader(name: string, value: string) {
    this.headers[name] = value
  }
  send() {}
  abort() {
    this.onabort?.()
  }
}

beforeEach(() => {
  FakeXHR.instances = []
  vi.useFakeTimers()
  vi.stubGlobal('XMLHttpRequest', FakeXHR)
  setCsrfToken('csrf')
})

afterEach(() => {
  setCsrfToken('')
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('uploadForm server progress', () => {
  it('sends X-Progress-Id and polls after the upload finishes until the response settles', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) =>
      new Response(JSON.stringify({ done: 3, total: 10, running: true }), { status: 200, headers: { 'Content-Type': 'application/json' } }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const onProgress = vi.fn()
    const onServerProgress = vi.fn()
    const pending = uploadForm<{ ok: boolean }>('/api/sites', new FormData(), onProgress, { onServerProgress })
    const xhr = FakeXHR.instances[0]!
    const progressId = xhr.headers['X-Progress-Id'] ?? ''
    expect(progressId).toMatch(/^[A-Za-z0-9_-]{1,64}$/)
    expect(xhr.headers['X-CSRF-Token']).toBe('csrf')

    // Nothing is polled while the browser is still uploading.
    await vi.advanceTimersByTimeAsync(1500)
    expect(fetchMock).not.toHaveBeenCalled()

    xhr.upload.onload?.()
    expect(onProgress).toHaveBeenCalledWith(1)
    await vi.advanceTimersByTimeAsync(1000)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0]?.[0]).toBe(`/api/progress/${progressId}`)
    expect(fetchMock.mock.calls[0]?.[1]?.credentials).toBe('same-origin')
    expect(onServerProgress).toHaveBeenCalledWith({ done: 3, total: 10, running: true })

    xhr.status = 201
    xhr.responseText = JSON.stringify({ ok: true })
    xhr.onload?.()
    await expect(pending).resolves.toEqual({ ok: true })

    await vi.advanceTimersByTimeAsync(3000)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('does not add a progress header or poll without the server progress callback', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const pending = uploadForm<{ ok: boolean }>('/api/holding/logo', new FormData(), vi.fn())
    const xhr = FakeXHR.instances[0]!
    expect(xhr.headers['X-Progress-Id']).toBeUndefined()
    xhr.upload.onload?.()
    await vi.advanceTimersByTimeAsync(2000)
    expect(fetchMock).not.toHaveBeenCalled()
    xhr.status = 200
    xhr.responseText = '{"ok":true}'
    xhr.onload?.()
    await expect(pending).resolves.toEqual({ ok: true })
  })
})

describe('waitUploadSettled', () => {
  it('waits until the progress entry is no longer running', async () => {
    let calls = 0
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) => {
      calls += 1
      return new Response(JSON.stringify({ done: 1, total: 2, running: calls < 3 }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    })
    vi.stubGlobal('fetch', fetchMock)
    let settled: boolean | undefined
    const promise = waitUploadSettled('entry-1', { intervalMs: 100, timeoutMs: 1000 }).then((value) => {
      settled = value
      return value
    })
    await vi.advanceTimersByTimeAsync(0)
    expect(calls).toBe(1)
    expect(settled).toBeUndefined()
    await vi.advanceTimersByTimeAsync(100)
    expect(calls).toBe(2)
    expect(settled).toBeUndefined()
    await vi.advanceTimersByTimeAsync(100)
    expect(calls).toBe(3)
    await expect(promise).resolves.toBe(true)
    expect(settled).toBe(true)
  })

  it('stops at once when the entry is missing and gives up on timeout', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response('{}', { status: 404 }))
      .mockResolvedValue(new Response(JSON.stringify({ done: 0, total: 1, running: true }), { status: 200, headers: { 'Content-Type': 'application/json' } }))
    vi.stubGlobal('fetch', fetchMock)
    await expect(waitUploadSettled('gone', { intervalMs: 100, timeoutMs: 1000 })).resolves.toBe(true)
    expect(fetchMock).toHaveBeenCalledTimes(1)

    const pending = waitUploadSettled('stuck', { intervalMs: 100, timeoutMs: 250 })
    await vi.advanceTimersByTimeAsync(300)
    await expect(pending).resolves.toBe(false)
  })

  it('reports an unknown result on another server error', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{}', { status: 500 })))
    await expect(waitUploadSettled('error', { intervalMs: 100, timeoutMs: 1000 })).resolves.toBe(false)
  })
})
