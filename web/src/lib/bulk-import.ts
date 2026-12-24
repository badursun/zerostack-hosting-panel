import type { Redirect } from '@/api/types'

/** The sidecar the site export tool writes next to each ZIP (BASE.zip + BASE.site.json). It is
 * the same file `zerostack admin import-sites` reads. */
const manifestFormat = 'zerostack-site-1'

/** The panel's limit of redirect rules per site; longer lists are cut like the command line does. */
export const maxRedirects = 1000

export type PlannedSite = {
  file: File
  name: string
  domain: string
  redirects: Redirect[]
  /** How many rules the site.json had, before the cut to maxRedirects. */
  redirectsInFile: number
  /** The site.json beside the ZIP could not be read as an export manifest. */
  badManifest: boolean
}

const isZip = (name: string) => name.toLowerCase().endsWith('.zip')
const manifestSuffix = '.site.json'

/** Whether a file name (without .zip) reads as a domain, as in example.com.zip. */
export function looksLikeDomain(s: string): boolean {
  return s.includes('.') && !/[\s/\\]/.test(s) && !s.startsWith('.') && !s.endsWith('.')
}

/** One site per ZIP. Name, domain and redirects come from the export's BASE.site.json when it is
 * among the files, else name and domain from the file name (example.com.zip). Other files are
 * left out. Sorted by file name. */
export async function planSites(files: File[]): Promise<PlannedSite[]> {
  const manifests = new Map<string, File>()
  for (const f of files) {
    if (f.name.toLowerCase().endsWith(manifestSuffix)) manifests.set(f.name.slice(0, -manifestSuffix.length), f)
  }
  const zips = files.filter((f) => isZip(f.name)).toSorted((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
  return Promise.all(
    zips.map(async (file) => {
      const base = file.name.slice(0, -'.zip'.length)
      const site: PlannedSite = { file, name: base, domain: '', redirects: [], redirectsInFile: 0, badManifest: false }
      if (looksLikeDomain(base)) {
        site.domain = base.toLowerCase().replace(/^www\./, '')
        site.name = site.domain
      }
      const sidecar = manifests.get(base)
      if (sidecar) {
        try {
          const m = JSON.parse(await sidecar.text()) as { format?: unknown; name?: unknown; domain?: unknown; redirects?: unknown }
          if (m.format !== manifestFormat || (m.redirects !== undefined && m.redirects !== null && !Array.isArray(m.redirects))) throw new Error('not a manifest')
          if (typeof m.name === 'string' && m.name) site.name = m.name
          if (typeof m.domain === 'string' && m.domain) site.domain = m.domain
          const rules = (m.redirects ?? []) as Redirect[]
          site.redirectsInFile = rules.length
          site.redirects = rules.slice(0, maxRedirects)
        } catch {
          site.badManifest = true
        }
      }
      return site
    }),
  )
}

/** Runs fn over items with at most limit at a time, in order of the list. */
export async function eachLimited<T>(items: T[], limit: number, fn: (item: T) => Promise<void>): Promise<void> {
  let next = 0
  const worker = async () => {
    while (next < items.length) await fn(items[next++]!)
  }
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker))
}
