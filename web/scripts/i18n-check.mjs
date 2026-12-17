// Verifies every locale against the English source: same keys, same placeholders,
// plural objects with an "other" form. Exits non-zero on any problem.
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

const dir = new URL('../src/locales/', import.meta.url).pathname
const load = (file) => JSON.parse(readFileSync(join(dir, file), 'utf8'))
const source = load('en.json')
const placeholders = (value) => {
  const text = typeof value === 'string' ? value : Object.values(value).join(' ')
  return [...new Set([...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]))].sort().join(',')
}
const shapeError = (value) => {
  if (typeof value === 'string') return null
  if (value && typeof value === 'object' && typeof value.other === 'string') return null
  return 'must be a string or a plural object with "other"'
}

let problems = 0
const report = (msg) => {
  problems++
  console.error(`i18n: ${msg}`)
}

for (const [key, value] of Object.entries(source)) {
  const err = shapeError(value)
  if (err) report(`en.json ${key} ${err}`)
}

for (const file of readdirSync(dir).filter((f) => f.endsWith('.json') && f !== 'en.json')) {
  const catalog = load(file)
  for (const key of Object.keys(source)) {
    if (!(key in catalog)) report(`${file} is missing "${key}"`)
  }
  for (const [key, value] of Object.entries(catalog)) {
    if (!(key in source)) {
      report(`${file} has unknown key "${key}"`)
      continue
    }
    const err = shapeError(value)
    if (err) report(`${file} ${key} ${err}`)
    else if (placeholders(value) !== placeholders(source[key]))
      report(`${file} ${key} placeholders {${placeholders(value)}} differ from en {${placeholders(source[key])}}`)
  }
}

if (problems > 0) process.exit(1)
console.log('i18n: all locales match en.json')
