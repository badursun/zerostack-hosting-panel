import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import en from '@/locales/en.json'
import {
  createTranslator,
  isLanguage,
  loadCatalog,
  negotiate,
  SOURCE_LANGUAGE,
  type Catalog,
  type Language,
  type Translate,
} from './i18n'

const STORAGE_KEY = 'zerostack.language'

type I18nValue = { lang: Language; t: Translate; setLanguage: (lang: Language) => void }
const I18nContext = createContext<I18nValue | null>(null)

function initialLanguage(): Language {
  const stored = typeof localStorage !== 'undefined' ? localStorage.getItem(STORAGE_KEY) : null
  if (stored && isLanguage(stored)) return stored
  return typeof navigator !== 'undefined' ? negotiate(navigator.languages ?? []) : SOURCE_LANGUAGE
}

export function I18nProvider({ children }: { children: React.ReactNode }) {
  const [lang, setLang] = useState<Language>(initialLanguage)
  const [catalog, setCatalog] = useState<Catalog>(en as Catalog)

  useEffect(() => {
    let current = true
    void loadCatalog(lang).then((loaded) => {
      if (current) setCatalog(loaded)
    })
    document.documentElement.lang = lang
    document.documentElement.dir = 'ltr'
    return () => {
      current = false
    }
  }, [lang])

  const setLanguage = useCallback((next: Language) => {
    localStorage.setItem(STORAGE_KEY, next)
    setLang(next)
  }, [])

  const value = useMemo(
    () => ({ lang, t: createTranslator(lang, catalog), setLanguage }),
    [lang, catalog, setLanguage],
  )
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}

export function useI18n(): I18nValue {
  const value = useContext(I18nContext)
  if (!value) throw new Error('useI18n needs an I18nProvider above it')
  return value
}
