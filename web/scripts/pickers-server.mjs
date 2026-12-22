// Serves the picker harness build with the same page CSP as the control server, so the
// browser tests see whether the new pickers break CSP (style nonce, inline style attributes).
import { createServer } from 'node:http'
import { readFile } from 'node:fs/promises'
import { extname, join, normalize } from 'node:path'

const root = new URL('../node_modules/.tmp/pickers-dist/', import.meta.url).pathname
const port = Number(process.env.PICKERS_PORT ?? 5279)
const nonce = 'pickertest'
const csp =
  `default-src 'self'; script-src 'self'; style-src 'self' 'nonce-${nonce}'; style-src-attr 'unsafe-inline'; ` +
  "img-src 'self' data: blob:; font-src 'self'; worker-src 'self' blob:; connect-src 'self'; object-src 'none'; " +
  "frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
const types = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.json': 'application/json',
  '.woff2': 'font/woff2',
}

createServer(async (req, res) => {
  const url = new URL(req.url ?? '/', 'http://127.0.0.1')
  const requestPath = url.pathname === '/' ? '/pickers.html' : url.pathname
  const file = normalize(join(root, requestPath))
  if (!file.startsWith(root)) {
    res.writeHead(403).end()
    return
  }
  try {
    let data = await readFile(file)
    if (file.endsWith('.html')) data = Buffer.from(data.toString('utf8').replaceAll('%CSP_NONCE%', nonce))
    res.writeHead(200, {
      'Content-Type': types[extname(file)] ?? 'application/octet-stream',
      'Content-Security-Policy': csp,
      'X-Content-Type-Options': 'nosniff',
      'Referrer-Policy': 'no-referrer',
    })
    res.end(data)
  } catch {
    res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' }).end('not found')
  }
}).listen(port, '127.0.0.1', () => {
  console.log(`pickers test server listening on http://127.0.0.1:${port}`)
})
