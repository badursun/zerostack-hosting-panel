import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'

/** A tiny S3-compatible bucket ("bkt") for the backup test. */
export async function startS3() {
  const objects = new Map<string, Buffer>()
  const server = createServer((req, res) => {
    const url = new URL(req.url ?? '/', 'http://s3')
    const key = decodeURIComponent(url.pathname.replace(/^\/bkt\/?/, ''))
    const chunks: Buffer[] = []
    req.on('data', (c: Buffer) => chunks.push(c))
    req.on('end', () => {
      if (req.method === 'PUT') {
        objects.set(key, Buffer.concat(chunks))
        return res.end()
      }
      if (req.method === 'DELETE') {
        objects.delete(key)
        return res.writeHead(204).end()
      }
      if (key === '') {
        const prefix = url.searchParams.get('prefix') ?? ''
        const items = [...objects]
          .filter(([k]) => k.startsWith(prefix))
          .map(([k, v]) => `<Contents><Key>${k}</Key><Size>${v.length}</Size><LastModified>${new Date().toISOString()}</LastModified></Contents>`)
        return res.end(`<ListBucketResult>${items.join('')}<IsTruncated>false</IsTruncated></ListBucketResult>`)
      }
      const body = objects.get(key)
      if (!body) return res.writeHead(404).end()
      res.writeHead(200, { 'Content-Length': body.length })
      res.end(req.method === 'HEAD' ? undefined : body)
    })
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, objects, stop: () => server.close() }
}
