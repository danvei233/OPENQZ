import ssh2 from 'ssh2'
const { Client } = ssh2
import { createHash } from 'node:crypto'
export const fingerprint = (key) =>
  'SHA256:' +
  createHash('sha256').update(key).digest('base64').replace(/=+$/, '')
export function bridge(socket, config) {
  const ssh = new Client()
  let channel,
    closed = false,
    cols = 80,
    rows = 24,
    ready = false
  const write = (data) => {
    if (socket.readyState === 1) socket.send(data)
  }
  function end(message) {
    if (closed) return
    closed = true
    if (message) write(message)
    channel?.destroy()
    ssh.end()
    socket.close()
  }
  socket.on('message', (data, binary) => {
    if (binary) {
      if (ready) channel.write(data)
      return
    }
    try {
      const win = JSON.parse(data.toString())
      if (
        ![win.rows, win.cols].every(
          (n) => Number.isInteger(n) && n >= 1 && n <= 2048,
        )
      )
        return end('Invalid size')
      cols = win.cols
      rows = win.rows
      if (ready) channel.setWindow(rows, cols, 0, 0)
    } catch {
      end('Invalid frame')
    }
  })
  socket.once('close', () => end()).once('error', () => end())
  ssh.on('error', () =>
    end('SSH connection failed. Check host fingerprint, key and target.'),
  )
  ssh.once('close', () => end())
  ssh.once('ready', () => {
    if (closed) return
    ssh.shell({ term: 'xterm-256color', cols, rows }, (err, stream) => {
      if (err || closed) return end('Unable to open terminal.')
      channel = stream
      channel.once('close', () => end()).on('error', () => end())
      channel.setWindow(rows, cols, 0, 0)
      ready = true
      write('ready')
      channel.on('data', write)
      channel.stderr.on('data', write)
    })
  })
  const { hostKey, ...options } = config
  try {
    ssh.connect({
      ...options,
      readyTimeout: 12000,
      keepaliveInterval: 15000,
      hostVerifier: (key) => fingerprint(key) === hostKey,
    })
  } catch {
    end('Invalid SSH configuration.')
  }
}
