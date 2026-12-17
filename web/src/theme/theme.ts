// Appearance: colour mode, accent, contrast and status palette. Stored per browser and applied
// as a class and data attributes on <html>; index.css holds the colours.
export type Mode = 'system' | 'light' | 'dark'
export const ACCENTS = ['blue', 'violet', 'emerald', 'orange', 'rose', 'slate'] as const
export type Accent = (typeof ACCENTS)[number]
export type Theme = { mode: Mode; accent: Accent; contrast: 'normal' | 'high'; status: 'standard' | 'cvd' }

const KEY = 'zerostack.theme'

function systemPrefers(query: string): boolean {
  return typeof window !== 'undefined' && !!window.matchMedia?.(query).matches
}

export function loadTheme(): Theme {
  const base: Theme = {
    mode: 'system',
    accent: 'blue',
    contrast: systemPrefers('(prefers-contrast: more)') ? 'high' : 'normal',
    status: 'standard',
  }
  try {
    const saved = JSON.parse(localStorage.getItem(KEY) ?? '{}') as Partial<Theme>
    return {
      mode: saved.mode === 'light' || saved.mode === 'dark' ? saved.mode : base.mode,
      accent: ACCENTS.includes(saved.accent as Accent) ? (saved.accent as Accent) : base.accent,
      contrast: saved.contrast === 'high' || saved.contrast === 'normal' ? saved.contrast : base.contrast,
      status: saved.status === 'cvd' ? 'cvd' : 'standard',
    }
  } catch {
    return base
  }
}

export function saveTheme(t: Theme) {
  localStorage.setItem(KEY, JSON.stringify(t))
}

export function isDark(t: Theme): boolean {
  return t.mode === 'dark' || (t.mode === 'system' && systemPrefers('(prefers-color-scheme: dark)'))
}

/** Applies a theme to <html>. */
export function applyTheme(t: Theme, dark = isDark(t)) {
  const html = document.documentElement
  html.classList.toggle('dark', dark)
  html.dataset.accent = t.accent
  html.dataset.contrast = t.contrast
  html.dataset.status = t.status
}
