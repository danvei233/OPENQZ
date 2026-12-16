// Single-user companion. The destination and private key are never set by the browser.
import { createServer } from 'node:http'
import { randomBytes } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { WebSocketServer } from 'ws'
import { bridge } from './bridge.mjs'
const {
  SSH_HOST: host,
  SSH_USER: username,
  SSH_KEY,
  SSH_HOST_KEY: hostKey,
  SSH_PORT = '22',
} = process.env
const port = Number(SSH_PORT)
if (
  !host ||
  !username ||
  !SSH_KEY ||
  !/^SHA256:[a-zA-Z0-9+/]{43}$/.test(hostKey || '') ||
  !Number.isInteger(port) ||
  port < 1 ||
  port > 65535
)
  throw Error(
    'Set SSH_HOST, SSH_USER, SSH_KEY and SSH_HOST_KEY (SHA256 fingerprint).',
  )
const config = {
  host,
  username,
  port,
  hostKey,
  privateKey: readFileSync(SSH_KEY),
}
const target = (username + '@' + host + ':' + port).replace(
  /[^A-Za-z0-9._@:\[\]-]/g,
  '',
)
const html = readFileSync(
  new URL('../dist/index.html', import.meta.url),
  'utf8',
)
  .replace(/<link rel="(?:manifest|apple-touch-icon)"[^>]*>/g, '')
  .replace('<head>', '<head><meta name="ssh-target" content="' + target + '">')
const path = '/' + randomBytes(24).toString('hex') + '/'
const ws = new WebSocketServer({
  noServer: true,
  maxPayload: 128 * 1024,
  perMessageDeflate: false,
})
let local
const server = createServer((req, res) => {
  if (req.method !== 'GET' || req.headers.host !== local || req.url !== path) {
    res.writeHead(404)
    return res.end()
  }
  res.writeHead(200, {
    'Content-Type': 'text/html; charset=utf-8',
    'Cache-Control': 'no-store',
    'Referrer-Policy': 'no-referrer',
    'X-Frame-Options': 'DENY',
    'Cross-Origin-Resource-Policy': 'same-origin',
  })
  res.end(html)
})
server.on('upgrade', (req, socket, head) => {
  if (
    req.headers.host !== local ||
    req.headers.origin !== 'http://' + local ||
    req.url !== path + 'ssh' ||
    ws.clients.size >= 12
  )
    return socket.destroy()
  ws.handleUpgrade(req, socket, head, (client) => bridge(client, config))
})
server.listen(0, '127.0.0.1', () => {
  local = '127.0.0.1:' + server.address().port
  console.log('Local SSH terminal · open privately  http://' + local + path)
})
