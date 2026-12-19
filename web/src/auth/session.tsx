import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import { api, setCsrfToken, setUnauthorizedHandler } from '@/api/client'

export type SessionInfo = {
  authenticated: boolean
  setup_required?: boolean
  username?: string
  csrf_token?: string
  /** The first steps after the installation are open. */
  onboarding?: boolean
}

type SessionValue = {
  session: SessionInfo | null
  loadError: boolean
  reload: () => Promise<void>
  login: (username: string, password: string) => Promise<void>
  setup: (token: string, username: string, password: string, language: string) => Promise<void>
  /** Opens the first steps again, or ends them. */
  setOnboarding: (open: boolean) => Promise<void>
  logout: () => Promise<void>
}

const SessionContext = createContext<SessionValue | null>(null)

export function SessionProvider({ children }: { children: React.ReactNode }) {
  const [session, setSession] = useState<SessionInfo | null>(null)
  const [loadError, setLoadError] = useState(false)

  const apply = useCallback((info: SessionInfo) => {
    setCsrfToken(info.csrf_token)
    setSession(info)
  }, [])

  const reload = useCallback(async () => {
    try {
      apply(await api<SessionInfo>('GET', '/api/session'))
      setLoadError(false)
    } catch {
      setLoadError(true)
    }
  }, [apply])

  // A 401 from any call means the session ended (timeout, password change elsewhere).
  useEffect(() => {
    setUnauthorizedHandler(() => apply({ authenticated: false }))
  }, [apply])

  useEffect(() => {
    let active = true
    api<SessionInfo>('GET', '/api/session')
      .then((info) => active && apply(info))
      .catch(() => active && setLoadError(true))
    return () => {
      active = false
    }
  }, [apply])

  const value = useMemo<SessionValue>(
    () => ({
      session,
      loadError,
      reload,
      login: async (username, password) => apply(await api('POST', '/api/session', { username, password })),
      setup: async (token, username, password, language) =>
        apply(await api('POST', '/api/setup', { token, username, password, language })),
      setOnboarding: async (open) => {
        await api('PUT', '/api/onboarding', { open })
        setSession((s) => (s ? { ...s, onboarding: open } : s))
      },
      logout: async () => {
        await api('DELETE', '/api/session').catch(() => undefined)
        apply({ authenticated: false })
      },
    }),
    [session, loadError, reload, apply],
  )
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}

export function useSession(): SessionValue {
  const v = useContext(SessionContext)
  if (!v) throw new Error('useSession needs a SessionProvider above it')
  return v
}
