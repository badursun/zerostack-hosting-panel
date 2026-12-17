/** Error returned by the API: a stable code the UI translates, plus parameters. */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly params: Record<string, string | number>

  constructor(status: number, code: string, params: Record<string, string | number> = {}) {
    super(code)
    this.status = status
    this.code = code
    this.params = params
  }
}

let csrfToken = ''

/** Sets the CSRF token sent with every state-changing request. */
export function setCsrfToken(token: string | undefined) {
  csrfToken = token ?? ''
}

/** The current CSRF token. */
export function csrf(): string {
  return csrfToken
}

/** Called when the server says the session is gone (set by the session provider). */
let onUnauthorized: () => void = () => undefined
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (method !== 'GET' && csrfToken) headers['X-CSRF-Token'] = csrfToken
  let res: Response
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'network')
  }
  const data: unknown = await res.json().catch(() => null)
  if (res.status === 401 && path !== '/api/session') onUnauthorized()
  if (!res.ok) {
    const err = (data as { error?: { code?: string; params?: Record<string, string | number> } } | null)?.error
    throw new ApiError(res.status, err?.code ?? 'internal', err?.params)
  }
  return data as T
}
