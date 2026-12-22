import { ApiError, csrf } from './client'

export type UploadServerProgress = { done: number; total: number; running: boolean }

export type UploadFormOptions = {
  signal?: AbortSignal
  /** A caller-chosen X-Progress-Id; otherwise a fresh one is made when onServerProgress is set. */
  progressId?: string
  /**
   * When set, sends a fresh X-Progress-Id header and, once the browser has finished uploading,
   * polls GET /api/progress/{id} each second until the request settles.
   */
  onServerProgress?: (progress: UploadServerProgress) => void
}

/** A fresh X-Progress-Id value the progress endpoint accepts. */
export function newUploadProgressId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  return `upload-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

/** Polls the server's ingest progress best-effort; the upload's own answer decides the outcome. */
export function pollUploadProgress(
  id: string,
  onProgress: (progress: UploadServerProgress) => void,
  signal?: AbortSignal,
  intervalMs = 1000,
): () => void {
  let stopped = false
  let timer: ReturnType<typeof setTimeout> | undefined
  const tick = async () => {
    if (stopped || signal?.aborted) return
    try {
      const res = await fetch(`/api/progress/${encodeURIComponent(id)}`, {
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
        signal,
      })
      if (res.ok) {
        const value = (await res.json()) as Partial<UploadServerProgress>
        if (!stopped && !signal?.aborted && typeof value.done === 'number' && typeof value.total === 'number') {
          onProgress({ done: value.done, total: value.total, running: !!value.running })
        }
      }
    } catch {
      /* best effort: the upload result decides */
    }
    if (!stopped && !signal?.aborted) timer = setTimeout(() => void tick(), intervalMs)
  }
  timer = setTimeout(() => void tick(), intervalMs)
  return () => {
    stopped = true
    if (timer !== undefined) clearTimeout(timer)
  }
}

/**
 * Waits until the server's progress entry is no longer running (or is gone), bounded by a
 * timeout. A cancelled request may still be committing; its entry stays running until the
 * handler returns. Returns true when the entry stopped or is gone (404); false on timeout,
 * a connection failure or another server error (the outcome is not known yet).
 */
export async function waitUploadSettled(
  id: string,
  options: { timeoutMs?: number; intervalMs?: number } = {},
): Promise<boolean> {
  const timeoutMs = options.timeoutMs ?? 10_000
  const intervalMs = options.intervalMs ?? 100
  const deadline = Date.now() + timeoutMs
  for (;;) {
    try {
      const res = await fetch(`/api/progress/${encodeURIComponent(id)}`, {
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
      })
      if (res.status === 404) return true
      if (!res.ok) return false
      const value = (await res.json()) as Partial<UploadServerProgress>
      if (value.running === false) return true
    } catch {
      return false
    }
    if (Date.now() >= deadline) return false
    await new Promise<void>((resolve) => setTimeout(resolve, intervalMs))
  }
}

/** Sends a multipart form with upload progress (fetch cannot report upload progress). */
export function uploadForm<T>(
  path: string,
  form: FormData,
  onProgress: (fraction: number) => void,
  options: UploadFormOptions = {},
): Promise<T> {
  let total = 0
  for (const value of form.values()) {
    if (value instanceof Blob) total += value.size
  }
  const progressId = options.progressId ?? (options.onServerProgress ? newUploadProgressId() : '')
  return new Promise((resolve, reject) => {
    if (options.signal?.aborted) {
      reject(new ApiError(0, 'request.cancelled'))
      return
    }
    const xhr = new XMLHttpRequest()
    let settled = false
    let stopProgress: (() => void) | undefined
    const finish = (fn: () => void) => {
      if (settled) return
      settled = true
      stopProgress?.()
      stopProgress = undefined
      options.signal?.removeEventListener('abort', abort)
      fn()
    }
    function abort() {
      xhr.abort()
      finish(() => reject(new ApiError(0, 'request.cancelled')))
    }
    options.signal?.addEventListener('abort', abort, { once: true })
    xhr.open('POST', path)
    xhr.withCredentials = true
    xhr.setRequestHeader('Accept', 'application/json')
    xhr.setRequestHeader('X-CSRF-Token', csrf())
    if (progressId) xhr.setRequestHeader('X-Progress-Id', progressId)
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(e.loaded / e.total)
    }
    xhr.upload.onload = () => {
      if (settled) return
      onProgress(1)
      if (progressId && options.onServerProgress) {
        stopProgress = pollUploadProgress(progressId, options.onServerProgress, options.signal)
      }
    }
    xhr.onerror = () => finish(() => reject(new ApiError(0, 'network')))
    xhr.onabort = () => finish(() => reject(new ApiError(0, 'request.cancelled')))
    xhr.onload = () => {
      let data: unknown = null
      try {
        data = JSON.parse(xhr.responseText)
      } catch {
        /* not JSON */
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        finish(() => resolve(data as T))
        return
      }
      const body = data as { error?: { code?: string; params?: Record<string, string | number> }; current?: unknown } | null
      const params: Record<string, string | number> = { ...body?.error?.params }
      if (body?.error?.code === 'upload.too_large' && total > 0 && params.size === undefined) params.size = total
      finish(() => reject(new ApiError(xhr.status, body?.error?.code ?? 'internal', params, body?.current)))
    }
    xhr.send(form)
  })
}
