import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import { applyTheme, loadTheme, saveTheme, type Theme } from './theme'

type Value = { theme: Theme; dark: boolean; setTheme: (patch: Partial<Theme>) => void }
const ThemeContext = createContext<Value | null>(null)

function prefersDark() {
  return !!window.matchMedia?.('(prefers-color-scheme: dark)').matches
}

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const [theme, set] = useState<Theme>(loadTheme)
  const [systemDark, setSystemDark] = useState(prefersDark)
  const dark = theme.mode === 'dark' || (theme.mode === 'system' && systemDark)

  useEffect(() => {
    applyTheme(theme, dark)
  }, [theme, dark])

  // Follow the operating system while the mode is "system".
  useEffect(() => {
    const mq = window.matchMedia?.('(prefers-color-scheme: dark)')
    const on = () => setSystemDark(prefersDark())
    mq?.addEventListener?.('change', on)
    return () => mq?.removeEventListener?.('change', on)
  }, [])

  const setTheme = useCallback((patch: Partial<Theme>) => {
    set((prev) => {
      const next = { ...prev, ...patch }
      saveTheme(next)
      return next
    })
  }, [])

  const value = useMemo(() => ({ theme, dark, setTheme }), [theme, dark, setTheme])
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
}

export function useTheme(): Value {
  const v = useContext(ThemeContext)
  if (!v) throw new Error('useTheme needs a ThemeProvider above it')
  return v
}
