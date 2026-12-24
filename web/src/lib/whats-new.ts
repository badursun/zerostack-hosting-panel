// "What's new" after an update: a short list per release, written for the person who runs the panel
// (not the change log). One file per release in src/whatsnew/<x.y.z>.json with an "en" and a "tr" list.

type Entry = Record<string, string[]>

const files = import.meta.glob<Entry>('../whatsnew/*.json', { eager: true, import: 'default' })

export const WHATS_NEW: Record<string, Entry> = Object.fromEntries(
  Object.entries(files).map(([path, entry]) => [path.replace(/^.*\/(.+)\.json$/, '$1'), entry]),
)

// Releases and release candidates only; a development build (v0.2.0-3-gabc1234) shows nothing.
const RELEASE = /^v?(\d+)\.(\d+)\.(\d+)(?:-rc\.\d+)?$/

/** The release a version belongs to: v0.2.0-rc.1 and v0.2.0 both give "0.2.0". */
export function releaseBase(version: string | undefined): string {
  const m = RELEASE.exec(version ?? '')
  return m ? `${m[1]}.${m[2]}.${m[3]}` : ''
}

function compare(a: string, b: string): number {
  const x = a.split('.').map(Number)
  const y = b.split('.').map(Number)
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return (x[i] ?? 0) - (y[i] ?? 0)
  return 0
}

export type WhatsNew = { version: string; items: string[] }

/**
 * What to show for the running version when the administrator last closed the window for `seen`:
 * every release after `seen` up to the running one, newest first. Empty when there is nothing.
 */
export function whatsNewFor(running: string | undefined, seen: string | undefined, lang: string, entries = WHATS_NEW): WhatsNew[] {
  const top = releaseBase(running)
  if (!top) return []
  const last = releaseBase(seen) || '0.0.0'
  return Object.keys(entries)
    .filter((v) => releaseBase(v) === v && compare(v, last) > 0 && compare(v, top) <= 0)
    .toSorted((a, b) => compare(b, a))
    .map((v) => ({ version: v, items: entries[v]?.[lang] ?? entries[v]?.en ?? [] }))
    .filter((n) => n.items.length > 0)
}
