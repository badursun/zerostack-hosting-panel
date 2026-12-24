import { describe, expect, it } from 'vitest'
import { eachLimited, maxRedirects, planSites } from './bulk-import'

const file = (name: string, body = 'x') => new File([body], name)

describe('planSites', () => {
  it('reads names and domains from site.json or the file name', async () => {
    const manifest = JSON.stringify({
      format: 'zerostack-site-1',
      name: 'Legacy Ltd',
      domain: 'legacy.example.com',
      redirects: [{ from: '/default.asp', to: '/', code: 301 }],
    })
    const plan = await planSites([
      file('notes.txt'),
      file('www.Example.com.zip'),
      file('legacy.zip'),
      file('legacy.site.json', manifest),
      file('old site.zip'),
      file('orphan.site.json', manifest),
    ])
    expect(plan.map((p) => [p.file.name, p.name, p.domain, p.redirects.length, p.badManifest])).toEqual([
      ['legacy.zip', 'Legacy Ltd', 'legacy.example.com', 1, false],
      ['old site.zip', 'old site', '', 0, false],
      ['www.Example.com.zip', 'example.com', 'example.com', 0, false],
    ])
  })

  it('flags a site.json that is not an export manifest', async () => {
    const plan = await planSites([file('a.example.com.zip'), file('a.example.com.site.json', '{"format":"other"}')])
    expect(plan[0]!.badManifest).toBe(true)
    expect(plan[0]!.domain).toBe('a.example.com')
  })

  it('cuts long redirect lists like the command line', async () => {
    const redirects = Array.from({ length: maxRedirects + 5 }, (_, i) => ({ from: `/p${i}.asp`, to: '/', code: 301 }))
    const plan = await planSites([file('b.example.com.zip'), file('b.example.com.site.json', JSON.stringify({ format: 'zerostack-site-1', redirects }))])
    expect(plan[0]!.redirects).toHaveLength(maxRedirects)
    expect(plan[0]!.redirectsInFile).toBe(maxRedirects + 5)
  })
})

describe('eachLimited', () => {
  it('never runs more than the limit at once and runs every item', async () => {
    let now = 0
    let peak = 0
    const seen: number[] = []
    await eachLimited([1, 2, 3, 4, 5], 2, async (n) => {
      now++
      peak = Math.max(peak, now)
      await new Promise((r) => setTimeout(r, 5))
      seen.push(n)
      now--
    })
    expect(peak).toBe(2)
    expect(seen.toSorted()).toEqual([1, 2, 3, 4, 5])
  })
})
