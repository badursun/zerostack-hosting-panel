import type { CloudflareDnsChange, CloudflareDnsRecord, Domain } from '@/api/types'

export type DnsKind = 'ok' | 'warn' | 'bad' | 'off'
type Kind = 'ok' | 'bad' | 'off'

export function dnsKind(d: Domain): DnsKind {
  if (d.dns_state === 'ok' || d.dns_state === 'proxied') return 'ok'
  if (d.dns_state === 'propagating' || d.dns_state === 'propagating_stale') return 'warn'
  return d.dns_state === 'mismatch' || d.dns_state === 'nxdomain' ? 'bad' : 'off'
}

export function sslKind(d: Domain): Kind {
  return d.tls_state === 'ready' ? 'ok' : d.tls_state === 'error' ? 'bad' : 'off'
}

export type RecordPair = { key: string; from: CloudflareDnsRecord | null; to: CloudflareDnsRecord | null; same: boolean }

/** The changes as lines of "this becomes that". A record that is deleted stands beside one that is
 * created in its place (a CNAME makes way for an A); records nobody touches come last. */
export function recordPairs(changes: CloudflareDnsChange[], current: CloudflareDnsRecord[] = []): RecordPair[] {
  const updates = changes.filter((c) => c.op === 'update').map((c) => ({ from: c.old ?? null, to: c.new ?? null }))
  const deleted = changes.flatMap((c) => (c.op === 'delete' && c.old ? [c.old] : []))
  const created = changes.flatMap((c) => (c.op === 'create' && c.new ? [c.new] : []))
  const replaced = Array.from({ length: Math.max(deleted.length, created.length) }, (_, i) => ({ from: deleted[i] ?? null, to: created[i] ?? null }))
  const touched = new Set(changes.map((c) => c.record_id).filter(Boolean))
  const kept = current.filter((r) => !r.id || !touched.has(r.id))
  return [
    ...[...updates, ...replaced].map((pair, i) => ({ ...pair, key: `change-${i}`, same: false })),
    ...kept.map((r, i) => ({ from: r, to: r, key: `kept-${r.id ?? i}`, same: true })),
  ]
}

/** The addresses a name has now beside those it needs. */
export function addressPairs(now: string, needed: string[]): { key: string; from: string | null; to: string | null; same: boolean }[] {
  const found = now.split(',').map((x) => x.trim()).filter(Boolean)
  const same = needed.filter((ip) => found.includes(ip))
  const wrong = found.filter((ip) => !needed.includes(ip))
  const missing = needed.filter((ip) => !found.includes(ip))
  return [
    ...Array.from({ length: Math.max(wrong.length, missing.length) }, (_, i) => ({ key: `change-${i}`, from: wrong[i] ?? null, to: missing[i] ?? null, same: false })),
    ...same.map((ip) => ({ key: ip, from: ip, to: ip, same: true })),
  ]
}
