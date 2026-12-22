/** True when two JSON-shaped values are equal by value (plain objects, arrays and primitives). */
export function sameValue(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true
  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false
    return a.every((v, i) => sameValue(v, b[i]))
  }
  if (a && b && typeof a === 'object' && typeof b === 'object') {
    const ak = Object.keys(a as object)
    const bk = Object.keys(b as object)
    if (ak.length !== bk.length) return false
    return ak.every((k) => k in (b as object) && sameValue((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k]))
  }
  return false
}

function isObject(v: unknown): v is Record<string, unknown> {
  return !!v && typeof v === 'object' && !Array.isArray(v)
}

/**
 * Three-way merge of plain values: where the local copy still equals the base, the newer
 * remote value wins (so unrelated changes elsewhere survive); where the local copy changed,
 * the local value is kept. Lists and primitive values are kept whole when the local side
 * changed, which lets a form keep its typed input while accepting remote changes elsewhere.
 */
export function mergeLocalOverRemote<T>(base: T, local: T, remote: T): T {
  if (sameValue(local, base)) return remote
  if (isObject(base) && isObject(local) && isObject(remote)) {
    const out: Record<string, unknown> = { ...remote }
    for (const key of new Set([...Object.keys(base), ...Object.keys(local), ...Object.keys(remote)])) {
      const b = base[key]
      const l = local[key]
      const r = remote[key]
      if (key in local && key in base && key in remote) out[key] = mergeLocalOverRemote(b, l, r)
      else if (key in local && !sameValue(l, b)) out[key] = l
      else if (key in remote) out[key] = r
      else delete out[key]
    }
    return out as T
  }
  return local
}
