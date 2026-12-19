import { ApiError } from '@/api/client'
import type { Translate } from '@/i18n/i18n'
import { sameValue } from './merge'

/** The current state of a 409 version conflict, typed as the matching GET answer. */
export function conflictCurrent<T>(err: unknown): T | undefined {
  if (err instanceof ApiError && err.status === 409 && err.code === 'version.conflict') return err.current as T
  return undefined
}

function plain(v: unknown): v is Record<string, unknown> {
  return !!v && typeof v === 'object' && !Array.isArray(v)
}

function show(v: unknown): string {
  if (v === null || v === undefined || v === '') return '—'
  if (Array.isArray(v)) return v.map(show).join(', ')
  if (typeof v === 'object') return JSON.stringify(v)
  return String(v)
}

/** Human-readable sentences for what changed between the state this tab read and the newer one. */
export function objectChanges(t: Translate, base: unknown, current: unknown, labels: Record<string, string> = {}): string[] {
  if (sameValue(base, current)) return []
  if (plain(base) && plain(current)) {
    const out: string[] = []
    for (const key of new Set([...Object.keys(base), ...Object.keys(current)])) {
      const b = base[key]
      const c = current[key]
      if (sameValue(b, c)) continue
      const label = labels[key] ?? key
      if (plain(b) && plain(c)) out.push(...objectChanges(t, b, c, labels))
      else out.push(t('conflict.item.changed', { label, from: show(b), to: show(c) }))
    }
    return out
  }
  return [t('conflict.item.changed', { label: '', from: show(base), to: show(current) })]
}

/** What changed in a list of keyed items: additions, removals and edits. */
export function keyedChanges<T>(
  t: Translate,
  base: readonly T[],
  current: readonly T[],
  key: (item: T) => string,
  render: (item: T) => string,
  label: string,
): string[] {
  const out: string[] = []
  const bMap = new Map(base.map((x) => [key(x), x]))
  const cMap = new Map(current.map((x) => [key(x), x]))
  for (const [k, item] of cMap) {
    if (!bMap.has(k)) out.push(t('conflict.item.added', { item: render(item) }))
    else if (!sameValue(bMap.get(k), item)) out.push(t('conflict.item.changed', { label, from: render(bMap.get(k)!), to: render(item) }))
  }
  for (const [k, item] of bMap) {
    if (!cMap.has(k)) out.push(t('conflict.item.removed', { item: render(item) }))
  }
  return out
}
