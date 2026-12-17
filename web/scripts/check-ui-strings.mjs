// Flags user-facing text written directly in components instead of going through t().
// Checks JSX text and the common text attributes. Tests are exempt.
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'

const root = new URL('../src/', import.meta.url).pathname
const ignoredDirs = new Set(['components/ui', 'test', 'locales'])
const files = []
const walk = (dir) => {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name)
    const rel = relative(root, path)
    if (statSync(path).isDirectory()) {
      if (!ignoredDirs.has(rel)) walk(path)
    } else if (name.endsWith('.tsx') && !name.endsWith('.test.tsx')) files.push(path)
  }
}
walk(root)

const letters = /\p{L}{2,}/u
// `(?<![=\s-])` skips arrows (`=> Promise<void>`) and comparisons (`a > b`), which are not JSX.
const jsxText = /(?<![=\s-])>\s*([^<>{}]*\p{L}[^<>{}]*?)\s*</gu
const attrs = /\b(?:title|placeholder|aria-label|alt|label)="([^"]*\p{L}[^"]*)"/gu

let problems = 0
for (const file of files) {
  const lines = readFileSync(file, 'utf8').split('\n')
  lines.forEach((line, i) => {
    if (line.trimStart().startsWith('//') || line.includes('i18n-ignore')) return
    for (const re of [jsxText, attrs]) {
      for (const match of line.matchAll(re)) {
        const text = match[1]?.trim() ?? ''
        if (letters.test(text) && !/^[=&|?:().,;\s\w]*\)\s*$/.test(text) && !text.includes('=>')) {
          problems++
          console.error(`${relative(process.cwd(), file)}:${i + 1}: literal UI text "${text}"`)
        }
      }
    }
  })
}
if (problems > 0) {
  console.error(`check-ui-strings: ${problems} literal string(s); move them to src/locales/en.json`)
  process.exit(1)
}
console.log('check-ui-strings: no literal UI strings')
