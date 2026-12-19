// Contrast of the colour tokens, computed from web/src/index.css with no dependencies. Covers every
// colour theme in light and dark, with normal and high contrast and the CVD status palette, so a
// token tweak cannot silently drop text below WCAG AA (4.5:1).
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { COLORS } from './theme'

type Context = { dark: boolean; theme: string; contrast: 'normal' | 'high'; status: 'standard' | 'cvd' }

const css = readFileSync(resolve(process.cwd(), 'src/index.css'), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')

type Rule = { selector: string; declarations: Record<string, string>; order: number }
const rules: Rule[] = []

function parseRules(source: string) {
  let i = 0
  while (i < source.length) {
    const open = source.indexOf('{', i)
    if (open === -1) break
    let start = i
    for (let k = open - 1; k >= i; k--) {
      if (source[k] === ';' || source[k] === '}') {
        start = k + 1
        break
      }
    }
    const prelude = source.slice(start, open).trim()
    let depth = 1
    let j = open + 1
    while (j < source.length && depth > 0) {
      if (source[j] === '{') depth++
      else if (source[j] === '}') depth--
      j++
    }
    const body = source.slice(open + 1, j - 1)
    if (/^@(layer|theme)/.test(prelude)) {
      parseRules(body)
    } else if (!prelude.startsWith('@') && body.includes('--')) {
      const declarations: Record<string, string> = {}
      for (const part of body.split(';')) {
        const match = part.match(/^\s*(--[\w-]+)\s*:\s*([\s\S]+?)\s*$/)
        if (match) declarations[match[1]!] = match[2]!
      }
      if (Object.keys(declarations).length > 0) {
        for (const selector of prelude.split(',').map((s) => s.trim())) rules.push({ selector, declarations, order: rules.length })
      }
    }
    i = j
  }
}
parseRules(css)

function matches(selector: string, ctx: Context): boolean {
  if (selector === ':root' || selector === '[data-theme]') return true
  if (selector === '.dark') return ctx.dark
  let match = selector.match(/^\[data-theme="([^"]+)"\]$/)
  if (match) return ctx.theme === match[1]
  match = selector.match(/^\.dark\[data-theme="([^"]+)"\]$/)
  if (match) return ctx.dark && ctx.theme === match[1]
  if (selector === ':root:not(.dark)[data-contrast="high"]') return !ctx.dark && ctx.contrast === 'high'
  if (selector === '.dark[data-contrast="high"]') return ctx.dark && ctx.contrast === 'high'
  if (selector === '[data-status="cvd"]') return ctx.status === 'cvd'
  if (selector === '.dark[data-status="cvd"]') return ctx.dark && ctx.status === 'cvd'
  return false
}

function specificity(selector: string): number {
  return (selector.match(/#/g)?.length ?? 0) * 100 + (selector.match(/\.[a-z-]+|\[[^\]]+\]|:[a-z-]+/g)?.length ?? 0)
}

function evalCalc(source: string): string {
  let out = source
  for (let guard = 0; out.includes('calc(') && guard < 50; guard++) {
    out = out.replace(/calc\(([^()]*)\)/g, (_, expression: string) => {
      const clean = expression.replace(/\s+/g, '')
      if (/[^0-9.+\-*/()]/.test(clean)) throw new Error(`Unsupported calc: ${expression}`)
      return String(Function(`return (${clean})`)())
    })
  }
  return out
}

function tokens(ctx: Context): Map<string, string> {
  const raw = new Map<string, string>()
  const active = rules
    .filter((rule) => matches(rule.selector, ctx))
    .toSorted((a, b) => specificity(a.selector) - specificity(b.selector) || a.order - b.order)
  for (const rule of active) for (const [name, value] of Object.entries(rule.declarations)) raw.set(name, value)
  const cache = new Map<string, string>()
  const value = (name: string, stack: string[] = []): string => {
    const cached = cache.get(name)
    if (cached !== undefined) return cached
    const source = raw.get(name)
    if (source === undefined || stack.includes(name)) throw new Error(`Unresolved token ${name}`)
    let out = ''
    let index = 0
    while (index < source.length) {
      const at = source.indexOf('var(', index)
      if (at === -1) {
        out += source.slice(index)
        break
      }
      out += source.slice(index, at)
      let depth = 1
      let end = at + 4
      while (end < source.length && depth > 0) {
        if (source[end] === '(') depth++
        else if (source[end] === ')') depth--
        end++
      }
      out += value(source.slice(at + 4, end - 1).trim(), [...stack, name])
      index = end
    }
    const resolved = evalCalc(out).trim()
    cache.set(name, resolved)
    return resolved
  }
  for (const name of raw.keys()) value(name)
  return cache
}

type Color = { rgb: [number, number, number]; alpha: number }

function color(value: string, alpha = 1): Color {
  const match = value.trim().match(/^oklch\(\s*([^\s/]+)\s+([^\s/]+)\s+([^\s/)]+)(?:\s*\/\s*([^\s)]+))?\s*\)$/)
  if (!match) throw new Error(`Unsupported colour ${value}`)
  const [, l, c, h, a] = match
  const L = Number(l)
  const C = Number(c)
  const H = (Number(h) * Math.PI) / 180
  const cube = (v: number) => v ** 3
  const lr = cube(L + 0.3963377774 * C * Math.cos(H) + 0.2158037573 * C * Math.sin(H))
  const mr = cube(L - 0.1055613458 * C * Math.cos(H) - 0.0638541728 * C * Math.sin(H))
  const sr = cube(L - 0.0894841775 * C * Math.cos(H) - 1.291485548 * C * Math.sin(H))
  const linear = [
    4.0767416621 * lr - 3.3077115913 * mr + 0.2309699292 * sr,
    -1.2684380046 * lr + 2.6097574011 * mr - 0.3413193965 * sr,
    -0.0041960863 * lr - 0.7034186147 * mr + 1.707614701 * sr,
  ]
  const clamp = (v: number) => Math.min(1, Math.max(0, v))
  const encode = (v: number) => {
    const n = clamp(v)
    return n <= 0.0031308 ? 12.92 * n : 1.055 * n ** (1 / 2.4) - 0.055
  }
  const alphaPart = a === undefined ? 1 : a.endsWith('%') ? Number(a.slice(0, -1)) / 100 : Number(a)
  return { rgb: linear.map(encode) as [number, number, number], alpha: alphaPart * alpha }
}

function over(top: Color, bottom: Color): Color {
  return { rgb: top.rgb.map((v, i) => v * top.alpha + bottom.rgb[i]! * (1 - top.alpha)) as [number, number, number], alpha: 1 }
}

function luminance({ rgb }: Color): number {
  const linear = rgb.map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4))
  return 0.2126 * linear[0]! + 0.7152 * linear[1]! + 0.0722 * linear[2]!
}

function ratio(a: Color, b: Color): number {
  const la = luminance(a)
  const lb = luminance(b)
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05)
}

describe('colour tokens meet WCAG AA in every theme', () => {
  it('keeps text and primary button states at 4.5:1 or more', () => {
    const failures: string[] = []
    for (const theme of COLORS) {
      for (const dark of [false, true]) {
        for (const contrast of ['normal', 'high'] as const) {
          for (const status of ['standard', 'cvd'] as const) {
            const ctx: Context = { dark, theme, contrast, status }
            const map = tokens(ctx)
            const token = (name: string) => map.get(`--${name}`)!
            const surfaceNames = ['background', 'card', 'popover', 'muted', 'secondary', 'accent', 'sidebar', 'sidebar-accent']
            const surfaces = Object.fromEntries(surfaceNames.map((name) => [name, color(token(name))]))
            const check = (label: string, foreground: Color, background: Color, minimum = 4.5) => {
              const value = ratio(foreground, background)
              if (value < minimum) {
                failures.push(`${dark ? 'dark' : 'light'}/${theme}/${contrast}/${status} ${label}: ${value.toFixed(2)}`)
              }
            }
            const primary = token('primary')
            const primaryColor = color(primary)
            const primaryForeground = color(token('primary-foreground'))
            const mutedForeground = color(token('muted-foreground'))
            const sidebarForeground = color(token('sidebar-foreground'))

            // Body text on every surface it can land on.
            check('foreground on background', color(token('foreground')), surfaces.background!)
            check('foreground on card', color(token('foreground')), surfaces.card!)
            check('foreground on popover', color(token('foreground')), surfaces.popover!)
            check('muted-foreground on background', mutedForeground, surfaces.background!)
            check('muted-foreground on card', mutedForeground, surfaces.card!)
            check('muted-foreground on popover', mutedForeground, surfaces.popover!)
            check('accent-foreground on accent', color(token('accent-foreground')), surfaces.accent!)
            check('secondary-foreground on secondary', color(token('secondary-foreground')), surfaces.secondary!)
            for (const name of ['muted', 'secondary', 'accent', 'sidebar', 'sidebar-accent']) {
              check(`muted-foreground on ${name}`, mutedForeground, surfaces[name]!)
            }
            // ManualFormsRow: muted description on primary/5 and its primary/10 hover.
            for (const name of ['background', 'card', 'popover', 'sidebar']) {
              const surface = surfaces[name]!
              check(`muted-foreground on primary/5 over ${name}`, mutedForeground, over({ ...primaryColor, alpha: 0.05 }, surface))
              check(`muted-foreground on primary/10 over ${name}`, mutedForeground, over({ ...primaryColor, alpha: 0.1 }, surface))
            }
            for (const name of ['background', 'card', 'popover', 'muted', 'secondary', 'accent', 'sidebar', 'sidebar-accent']) {
              const surface = surfaces[name]!
              const onTint = (alpha: number) => over({ ...primaryColor, alpha }, surface)
              // Primary button: resting and hover (bg-primary/90); focus adds a ring, not a colour change.
              check('primary-foreground on primary', primaryForeground, primaryColor)
              check(`primary-foreground on primary/90 over ${name}`, primaryForeground, onTint(0.9))
              // Primary text and icons (links, tinted badges, avatar initials, selected rows).
              check(`primary on ${name}`, primaryColor, surface)
              check(`primary on primary/10 over ${name}`, primaryColor, onTint(0.1))
              // Icon blocks inside a primary/5 button (non-text graphic): 3:1 is enough.
              check(`icon on primary/10 over primary/10 over ${name}`, primaryColor, over({ ...primaryColor, alpha: 0.1 }, onTint(0.1)), 3)
            }
            // Sidebar labels and primary text.
            check('sidebar-foreground on sidebar', sidebarForeground, surfaces.sidebar!)
            check('sidebar-foreground on sidebar-accent', sidebarForeground, surfaces['sidebar-accent']!)
            check('sidebar-foreground/70 on sidebar', over({ ...sidebarForeground, alpha: 0.7 }, surfaces.sidebar!), surfaces.sidebar!)
            // Focus ring (primary) stays distinct from the surfaces it sits on.
            for (const name of ['background', 'card']) check(`focus ring on ${name}`, primaryColor, surfaces[name]!, 3)
            // Status badges keep their text against their tinted backgrounds.
            for (const kind of ['ok', 'warn', 'bad']) {
              const fg = color(token(`status-${kind}-fg`))
              for (const name of ['background', 'card']) {
                const tint = over({ ...color(token(`status-${kind}`)), alpha: kind === 'warn' ? 0.16 : 0.13 }, surfaces[name]!)
                check(`status-${kind} on ${name}`, fg, tint)
              }
            }
          }
        }
      }
    }
    expect(failures).toEqual([])
  })
})
