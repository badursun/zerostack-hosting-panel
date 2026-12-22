import en from '@/locales/en.json'

/** Message keys are the keys of the English catalog, so a missing key is a type error. */
export type MessageKey = keyof typeof en
type PluralForms = Partial<Record<Intl.LDMLPluralRule, string>> & { other: string }
type Message = string | PluralForms
export type Catalog = Record<string, Message>
export type Params = Record<string, string | number>

export const SOURCE_LANGUAGE = 'en'
export const LANGUAGES = ['en', 'tr'] as const
export type Language = (typeof LANGUAGES)[number]

const loaders = import.meta.glob<Catalog>(['../locales/*.json', '!../locales/en.json'], { import: 'default' })
const cache = new Map<string, Catalog>([[SOURCE_LANGUAGE, en as Catalog]])

export function isLanguage(value: string): value is Language {
  return (LANGUAGES as readonly string[]).includes(value)
}

/** Picks the first supported language from a preference list (e.g. navigator.languages). */
export function negotiate(preferred: readonly string[]): Language {
  for (const tag of preferred) {
    const base = tag.toLowerCase().split('-')[0] ?? ''
    if (isLanguage(base)) return base
  }
  return SOURCE_LANGUAGE
}

export async function loadCatalog(lang: Language): Promise<Catalog> {
  const cached = cache.get(lang)
  if (cached) return cached
  const load = loaders[`../locales/${lang}.json`]
  if (!load) return cache.get(SOURCE_LANGUAGE)!
  const catalog = await load()
  cache.set(lang, catalog)
  return catalog
}

function interpolate(template: string, params: Params | undefined): string {
  if (!params) return template
  return template.replace(/\{(\w+)\}/g, (match, name: string) =>
    name in params ? String(params[name]) : match,
  )
}

/** Builds a translate function for one language; missing keys fall back to English, then to the key. */
export function createTranslator(lang: Language, catalog: Catalog): Translate {
  const plural = new Intl.PluralRules(lang)
  const fallback = cache.get(SOURCE_LANGUAGE)!
  const t = ((key: MessageKey, params?: Params): string => {
    const message = catalog[key] ?? fallback[key]
    if (message === undefined) return key
    if (typeof message === 'string') return interpolate(message, params)
    const count = Number(params?.count ?? 0)
    const form = message[plural.select(count)] ?? message.other
    return interpolate(form, params)
  }) as Translate
  t.lang = lang
  return t
}

export type Translate = ((key: MessageKey, params?: Params) => string) & { lang: Language }
