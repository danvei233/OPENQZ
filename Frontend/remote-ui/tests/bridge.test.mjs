import test from 'node:test'
import assert from 'node:assert/strict'
import { once, EventEmitter } from 'node:events'
import ssh2 from 'ssh2'
const { Server, utils } = ssh2
import { bridge, fingerprint } from '../server/bridge.mjs'
function key() {
  return utils.generateKeyPairSync('ed25519').private
}
class Transport extends EventEmitter {
  readyState = 1
  send(d) {
    this.emit('send', d)
  }
  close() {
    this.readyState = 3
    this.emit('close')
  }
}
test(
  'SSH bridge verifies a temporary local host, forwards PTY input/output and resizes, rejects mismatches',
  { timeout: 8500 },
  async (t) => {
    const hostKey = key(),
      privateKey = key()
    const server = new Server({ hostKeys: [hostKey] }, (client) => {
      client
        .on('error', () => {})
        .on('authentication', (ctx) => {
          if (
            ctx.method === 'publickey' &&
            ctx.key.data.equals(utils.parseKey(privateKey).getPublicSSH())
          )
            ctx.accept()
          else ctx.reject()
        })
        .on('ready', () =>
          client.on('session', (accept) => {
            const session = accept()
            let channel
            session
              .on('pty', (accept) => accept())
              .on('shell', (accept) => {
                channel = accept()
                channel.on('data', (d) => channel.write('echo ' + d))
              })
              .on('window-change', (accept, reject, info) => {
                if (accept) accept()
                if (info.cols === 109) channel?.write('size ' + info.rows)
              })
          }),
        )
    })
    server.listen(0, '127.0.0.1')
    await once(server, 'listening')
    t.after(() => server.close())
    const opts = {
      host: '127.0.0.1',
      port: server.address().port,
      username: 'demo',
      privateKey,
      hostKey: fingerprint(utils.parseKey(hostKey).getPublicSSH()),
    }
    const s = new Transport()
    t.after(() => s.close())
    const read = async () => String((await once(s, 'send'))[0])
    let reply = read()
    bridge(s, opts)
    assert.equal(await reply, 'ready')
    reply = read()
    s.emit('message', Buffer.from('pwd\r'), true)
    assert.equal(await reply, 'echo pwd\r')
    reply = read()
    s.emit('message', JSON.stringify({ cols: 109, rows: 40 }), false)
    assert.equal(await reply, 'size 40')
    s.close()
    const bad = new Transport(),
      result = once(bad, 'send')
    bridge(bad, { ...opts, hostKey: 'mismatch' })
    assert.match(String((await result)[0]), /failed/)
  },
)
