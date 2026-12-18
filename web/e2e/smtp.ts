import { createServer, type Socket } from 'node:net'
import type { AddressInfo } from 'node:net'

/** A minimal local SMTP server that keeps what it receives. */
export async function startSMTP() {
  const mails: string[] = []
  const sockets = new Set<Socket>()
  const server = createServer((socket) => {
    sockets.add(socket)
    socket.on('close', () => sockets.delete(socket))
    socket.on('error', () => undefined)
    let buffer = ''
    let data = false
    socket.write('220 e2e ESMTP\r\n')
    socket.on('data', (chunk) => {
      buffer += chunk.toString('utf8')
      for (;;) {
        const end = buffer.indexOf(data ? '\r\n.\r\n' : '\r\n')
        if (end < 0) return
        const part = buffer.slice(0, end)
        buffer = buffer.slice(end + (data ? 5 : 2))
        if (data) {
          mails.push(part)
          data = false
          socket.write('250 stored\r\n')
        } else if (/^DATA/i.test(part)) {
          data = true
          socket.write('354 go ahead\r\n')
        } else if (/^QUIT/i.test(part)) {
          socket.end('221 bye\r\n')
        } else socket.write('250 ok\r\n')
      }
    })
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  return {
    port: (server.address() as AddressInfo).port,
    mails,
    stop: () => {
      for (const s of sockets) s.destroy()
      server.close()
    },
  }
}
