const messagePrefix = 'openqz:instance-embed:'
const loopback = new Set(['127.0.0.1', 'localhost', '[::1]'])

export function instanceEmbedUrl(location, configuredOrigin, dev) {
  let origin = location.origin
  if (configuredOrigin) {
    const configured = new URL(configuredOrigin)
    if ((configured.protocol !== 'https:' && !(configured.protocol === 'http:' && loopback.has(configured.hostname)))
      || configured.username || configured.password || configured.pathname !== '/' || configured.search || configured.hash) {
      throw new Error('用户台地址配置无效')
    }
    origin = configured.origin
  }
  else if (dev && loopback.has(location.hostname)) {
    const url = new URL(location.origin)
    url.port = location.port === '15173' ? '15174' : '5188'
    origin = url.origin
  }
  return new URL('/admin-instance.html', origin)
}

export function acceptsEmbedMessage(event, source, origin) {
  return Boolean(source && event.source === source && event.origin === origin
    && typeof event.data?.type === 'string' && event.data.type.startsWith(messagePrefix))
}
