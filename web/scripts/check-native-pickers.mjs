// Fails when a native <select> or a native date field survives in the panel. Use
// ui/select.tsx (Radix Select) and ui/date-picker.tsx (single date / range) instead.
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'

const root = new URL('../src/', import.meta.url).pathname
const files = []
const walk = (dir) => {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) walk(path)
    else if (/\.(tsx|ts)$/.test(name)) files.push(path)
  }
}
walk(root)

const checks = [
  { kind: 'native <select>', pattern: /<select\b/g },
  { kind: 'native date field', pattern: /\btype\s*=\s*["'](date|datetime-local|time|month|week)["']/g },
]

let problems = 0
for (const file of files) {
  const lines = readFileSync(file, 'utf8').split('\n')
  lines.forEach((line, i) => {
    if (line.trimStart().startsWith('//')) return
    for (const check of checks) {
      if ([...line.matchAll(check.pattern)].length > 0) {
        problems++
        console.error(`${relative(process.cwd(), file)}:${i + 1}: ${check.kind}; use @/ui/select or @/ui/date-picker`)
      }
    }
  })
}
if (problems > 0) {
  console.error(`check-native-pickers: ${problems} native picker(s); replace them with the shared components`)
  process.exit(1)
}
console.log('check-native-pickers: no native select or date fields')
