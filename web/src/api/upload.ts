import { ApiError, csrf } from './client'

/** Sends a multipart form with upload progress (fetch cannot report upload progress). */
export function uploadForm<T>(path: string, form: FormData, onProgress: (fraction: number) => void): Promise<T> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', path)
    xhr.withCredentials = true
    xhr.setRequestHeader('Accept', 'application/json')
    xhr.setRequestHeader('X-CSRF-Token', csrf())
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(e.loaded / e.total)
    }
    xhr.upload.onload = () => onProgress(1)
    xhr.onerror = () => reject(new ApiError(0, 'network'))
    xhr.onload = () => {
      let data: unknown = null
      try {
        data = JSON.parse(xhr.responseText)
      } catch {
        /* not JSON */
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(data as T)
        return
      }
      const body = data as { error?: { code?: string; params?: Record<string, string | number> }; current?: unknown } | null
      reject(new ApiError(xhr.status, body?.error?.code ?? 'internal', body?.error?.params, body?.current))
    }
    xhr.send(form)
  })
}
