// What the page takes from the README files and the changelog, so it is written down only once.

export const escape = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')

/** `code` and **bold**; everything else is text. */
export const inline = (s) => escape(s).replace(/`([^`]+)`/g, '<code>$1</code>').replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')

/** The newest stable version in the changelog. */
export function latestVersion(changelog) {
  const found = /^## \[(\d+\.\d+\.\d+)\]/m.exec(changelog)
  if (!found) throw new Error('CHANGELOG.md has no stable version')
  return `v${found[1]}`
}

/** The comparison table: name, what it does, what ZeroStack does, what ZeroStack leaves out. */
export function comparison(readme, file) {
  const rows = [...readme.matchAll(/^\| \*\*([^*|]+)\*\* \| ([^|]+) \| ([^|]+) \| ([^|]+) \|$/gm)].map((m) => m.slice(1).map((s) => s.trim()))
  if (rows.length < 5) throw new Error(`${file}: the comparison table was not found (${rows.length} rows)`)
  return rows.map(([name, ...cells]) => ({ name, cells }))
}

/** The two lists in the box at the top: what was tried outside the tests and what was not. */
export function tried(readme, lang, file) {
  const box = readme.split('\n').filter((l) => l.startsWith('>')).map((l) => l.replace(/^> ?/, ''))
  const paragraphs = box.join('\n').split(/\n\n/).map((p) => p.replace(/\n/g, ' ').trim()).slice(-2)
  const lists = paragraphs.map((p) => {
    const items = p.slice(p.indexOf(':') + 1).trim().replace(/\.$/, '').split(/;\s+/)
    return items.map((item) => {
      const text = item.replace(/^and /, '')
      return text[0].toLocaleUpperCase(lang) + text.slice(1)
    })
  })
  if (lists.length !== 2 || lists.some((l) => l.length < 2)) throw new Error(`${file}: the lists of what was tried were not found`)
  return { tried: lists[0], untried: lists[1] }
}
