import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { api, setCsrfToken, setUnauthorizedHandler } from '@/api/client'
import { clearAllDrafts } from '@/lib/drafts'
import { setBusinessTimeZone } from '@/lib/format'

export type SessionInfo = {
  authenticated: boolean
  setup_required?: boolean
  username?: string
  csrf_token?: string
  /** IANA zone the server uses for calendar days; the panel computes date presets in it. */
  business_timezone?: string
  /** The first steps after the installation are open. */
  onboarding?: boolean
  /** The running version, and the release whose "What's new" the administrator closed last. */
  version?: string
  whats_new_seen?: string
}

type SessionValue = {
  session: SessionInfo | null
  loadError: boolean
  reload: () => Promise<void>
  /** Signs in; second carries the code from the app or a recovery code when the second step is on. */
  login: (username: string, password: string, second?: { code?: string; recovery_code?: string }) => Promise<void>
  setup: (token: string, username: string, password: string, language: string) => Promise<void>
  /** Opens the first steps again, or ends them. */
  setOnboarding: (open: boolean) => Promise<void>
  /** Stores on the server that the "What's new" of the running version was seen. */
  markWhatsNewSeen: () => Promise<void>
  logout: () => Promise<void>
}

const SessionContext = createContext<SessionValue | null>(null)

export function SessionProvider({ children }: { children: React.ReactNode }) {
  const queryClient = useQueryClient()
  const [session, setSession] = useState<SessionInfo | null>(null)
  const [loadError, setLoadError] = useState(false)

  const apply = useCallback((info: SessionInfo) => {
    setCsrfToken(info.csrf_token)
    setBusinessTimeZone(info.business_timezone)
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
  // Drop every cached response so the login screen cannot show anything from the old session.
  useEffect(() => {
    setUnauthorizedHandler(() => {
      queryClient.clear()
      apply({ authenticated: false })
    })
  }, [apply, queryClient])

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
      login: async (username, password, second) => apply(await api('POST', '/api/session', { username, password, ...second })),
      setup: async (token, username, password, language) =>
        apply(await api('POST', '/api/setup', { token, username, password, language })),
      setOnboarding: async (open) => {
        await api('PUT', '/api/onboarding', { open })
        setSession((s) => (s ? { ...s, onboarding: open } : s))
      },
      markWhatsNewSeen: async () => {
        const { whats_new_seen } = await api<{ whats_new_seen: string }>('POST', '/api/whats-new/seen')
        setSession((s) => (s ? { ...s, whats_new_seen } : s))
      },
      logout: async () => {
        clearAllDrafts()
        await api('DELETE', '/api/session').catch(() => undefined)
        queryClient.clear()
        apply({ authenticated: false })
      },
    }),
    [session, loadError, reload, apply, queryClient],
  )
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}

export function useSession(): SessionValue {
  const v = useContext(SessionContext)
  if (!v) throw new Error('useSession needs a SessionProvider above it')
  return v
}
