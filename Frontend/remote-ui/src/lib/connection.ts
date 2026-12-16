// The local demo keeps an activity ID for the entire reconnect cycle.
export function newActivityId() {
  if (typeof globalThis.crypto.randomUUID === 'function')
    return crypto.randomUUID()
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 15) | 64
  bytes[8] = (bytes[8] & 63) | 128
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  return [
    hex.slice(0, 8),
    hex.slice(8, 12),
    hex.slice(12, 16),
    hex.slice(16, 20),
    hex.slice(20),
  ].join('-')
}

export function connectionCycle(
  update: (attempt: number) => void,
  ready: () => void,
  isOnline: () => boolean,
) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let attempt = 0
  function cancel() {
    clearTimeout(timer)
    timer = undefined
  }
  function finish() {
    cancel()
    ready()
  }
  function retry() {
    update(++attempt)
    timer = setTimeout(() => {
      if (attempt >= 2 && isOnline()) finish()
      else retry()
    }, 2100)
  }
  function start(reconnecting: boolean) {
    cancel()
    attempt = 0
    if (reconnecting) retry()
    else {
      update(0)
      timer = setTimeout(finish, 1800)
    }
  }
  function online() {
    if (timer === undefined || !attempt) return
    cancel()
    timer = setTimeout(() => (isOnline() ? finish() : retry()), 650)
  }
  return { start, cancel, online }
}
