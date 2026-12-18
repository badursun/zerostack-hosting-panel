// Appearance: colour mode, theme, contrast and status palette. Stored per browser and applied
// as a class and data attributes on <html>; index.css holds the colours.
export type Mode = 'system' | 'light' | 'dark'
export const COLORS = ['default', 'ocean', 'lavender', 'forest', 'sunset', 'rose', 'sand', 'graphite'] as const
export type Color = (typeof COLORS)[number]
export type Theme = { mode: Mode; color: Color; contrast: 'normal' | 'high'; status: 'standard' | 'cvd' }

const KEY = 'zerostack.theme'

function systemPrefers(query: string): boolean {
  return typeof window !== 'undefined' && !!window.matchMedia?.(query).matches
}

export function loadTheme(): Theme {
  const base: Theme = {
    mode: 'system',
    color: 'default',
    contrast: systemPrefers('(prefers-contrast: more)') ? 'high' : 'normal',
    status: 'standard',
  }
  try {
    const saved = JSON.parse(localStorage.getItem(KEY) ?? '{}') as Partial<Theme>
    return {
      mode: saved.mode === 'light' || saved.mode === 'dark' ? saved.mode : base.mode,
      color: COLORS.includes(saved.color as Color) ? (saved.color as Color) : base.color,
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
  html.dataset.theme = t.color
  html.dataset.contrast = t.contrast
  html.dataset.status = t.status
}
