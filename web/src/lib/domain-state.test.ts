import { expect, it } from 'vitest'
import type { CloudflareDnsRecord, Domain } from '@/api/types'
import { addressPairs, dnsKind, recordPairs } from './domain-state'

const rec = (id: string, type: string, content: string): CloudflareDnsRecord => ({ id, type, name: 'a.example.com', content, ttl: 1, proxied: false })
const short = (pairs: { from: CloudflareDnsRecord | null; to: CloudflareDnsRecord | null; same: boolean }[]) => pairs.map((p) => [p.from?.content ?? null, p.to?.content ?? null, p.same])

it('puts what goes beside what comes in its place', () => {
  const kept = rec('1', 'A', '192.0.2.1')
  const gone = rec('2', 'A', '192.0.2.9')
  const extra = rec('3', 'A', '192.0.2.8')
  const name = kept.name
  expect(
    short(
      recordPairs(
        [
          { op: 'delete', record_id: '2', type: 'A', name, old: gone },
          { op: 'delete', record_id: '3', type: 'A', name, old: extra },
          { op: 'create', type: 'AAAA', name, new: rec('', 'AAAA', '2001:db8::1') },
        ],
        [kept, gone, extra],
      ),
    ),
  ).toEqual([
    ['192.0.2.9', '2001:db8::1', false],
    ['192.0.2.8', null, false],
    ['192.0.2.1', '192.0.2.1', true],
  ])
})

it('pairs records name by name when a domain and its www are fixed together', () => {
  const at = (name: string, id: string, type: string, content: string): CloudflareDnsRecord => ({ id, type, name, content, ttl: 1, proxied: false })
  const oldWww = at('www.example.com', '9', 'CNAME', 'old.example.net')
  const pairs = recordPairs(
    [
      { op: 'create', type: 'A', name: 'example.com', new: at('example.com', '', 'A', '192.0.2.1') },
      { op: 'delete', record_id: '9', type: 'CNAME', name: 'www.example.com', old: oldWww },
      { op: 'create', type: 'A', name: 'www.example.com', new: at('www.example.com', '', 'A', '192.0.2.1') },
    ],
    [oldWww],
  )
  expect(pairs.map((p) => [p.name, p.from?.content ?? null, p.to?.content ?? null])).toEqual([
    ['example.com', null, '192.0.2.1'],
    ['www.example.com', 'old.example.net', '192.0.2.1'],
  ])
})

it('compares the addresses a name has with those it needs', () => {
  const of = (now: string, needed: string[]) => addressPairs(now, needed).map((p) => [p.from, p.to, p.same])
  expect(of('', ['192.0.2.1'])).toEqual([[null, '192.0.2.1', false]])
  expect(of('198.51.100.1, 192.0.2.1', ['192.0.2.1', '2001:db8::1'])).toEqual([
    ['198.51.100.1', '2001:db8::1', false],
    ['192.0.2.1', '192.0.2.1', true],
  ])
})

it('shows a correct Cloudflare record that is still propagating as a warning', () => {
  const domain = { name: 'a.example.com', display: 'a.example.com', primary: true, redirect: false, proxy_state: 'applied', tls_state: 'not_checked' } as Domain
  expect(dnsKind({ ...domain, dns_state: 'propagating' })).toBe('warn')
  expect(dnsKind({ ...domain, dns_state: 'propagating_stale' })).toBe('warn')
  expect(dnsKind({ ...domain, dns_state: 'nxdomain' })).toBe('bad')
  expect(dnsKind({ ...domain, dns_state: 'proxied' })).toBe('ok')
})
