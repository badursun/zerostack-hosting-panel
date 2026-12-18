// The editor must use the DOMPurify package and not the older copy inside Monaco: an audit of the
// packages does not see that copy. vite.config.ts replaces it; this fails when that stops working.
import { readdirSync, readFileSync } from 'node:fs'

const read = (path) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8')
const wanted = JSON.parse(read('node_modules/dompurify/package.json')).version
const copy = /DOMPurify (\d+\.\d+\.\d+)/.exec(read('node_modules/monaco-editor/esm/vs/base/browser/dompurify/dompurify.js'))?.[1]
const bundle = readdirSync(new URL('../dist/assets/', import.meta.url))
  .filter((name) => name.endsWith('.js'))
  .map((name) => read(`dist/assets/${name}`))
const has = (version) => bundle.some((js) => new RegExp(`["'\`]${version.replaceAll('.', '\\.')}["'\`]`).test(js))

if (!has(wanted) || (copy && copy !== wanted && has(copy))) {
  console.error(`check-bundle: the bundle must have DOMPurify ${wanted} and not Monaco's copy ${copy}`)
  process.exit(1)
}
console.log(`check-bundle: DOMPurify ${wanted}`)
