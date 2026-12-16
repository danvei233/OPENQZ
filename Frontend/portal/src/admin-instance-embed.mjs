import { normalizeOpenQzId } from './openqz-id.mjs'

export const embedMessages = Object.freeze({
  ready: 'openqz:instance-embed:ready',
  init: 'openqz:instance-embed:init',
  theme: 'openqz:instance-embed:theme',
  themeRequest: 'openqz:instance-embed:theme-request',
  active: 'openqz:instance-embed:active',
  loaded: 'openqz:instance-embed:loaded',
  expired: 'openqz:instance-embed:expired',
})

export function parseAdminOrigins(value = '') {
  return [...new Set(value.split(',').flatMap((entry) => {
    try {
      const url = new URL(entry.trim())
      return ['https:', 'http:'].includes(url.protocol)
        && !url.username && !url.password && url.pathname === '/' && !url.search && !url.hash ? [url.origin] : []
    } catch {
      return []
    }
  }))]
}

const isThemeMode = (mode) => mode === 'light' || mode === 'dark'

export function createAdminEmbedSession({ parent, origins }) {
  let current = null
  let parentOrigin = ''
  let expiredToken = ''
  return {
    get current() { return current },
    announce(knownOrigin) {
      const targets = knownOrigin && origins.has(knownOrigin) ? [knownOrigin] : origins
      for (const origin of targets) parent.postMessage({ type: embedMessages.ready }, origin)
    },
    receive(event) {
      const data = event.data
      if (event.source !== parent || !origins.has(event.origin) || !data || typeof data !== 'object') return null
      if (parentOrigin && parentOrigin !== event.origin) return null

      const instanceId = data.type === embedMessages.init ? normalizeOpenQzId(data.instanceId) : null
      if (data.type === embedMessages.init
        && instanceId !== null
        && typeof data.token === 'string' && data.token && data.token.length <= 1024
        && isThemeMode(data.mode) && typeof data.canWrite === 'boolean'
        && (!current || current.instanceId === instanceId)) {
        parentOrigin = event.origin
        if (current?.token !== data.token) expiredToken = ''
        current = {
          instanceId, token: data.token, mode: data.mode, canWrite: data.canWrite,
          active: typeof data.active === 'boolean' ? data.active : (current?.active ?? true),
        }
        return current
      }
      if (current && data.type === embedMessages.theme && isThemeMode(data.mode)) {
        current = { ...current, mode: data.mode }
        return current
      }
      if (current && data.type === embedMessages.active && typeof data.active === 'boolean') {
        current = { ...current, active: data.active }
        return current
      }
      return null
    },
    requestTheme(mode) {
      if (current?.active && isThemeMode(mode)) {
        parent.postMessage({ type: embedMessages.themeRequest, mode }, parentOrigin)
      }
    },
    notify(type, token) {
      if (!current || ![embedMessages.loaded, embedMessages.expired].includes(type)) return
      if (type === embedMessages.expired) {
        if (token !== current.token || token === expiredToken) return
        expiredToken = token
      }
      parent.postMessage({ type }, parentOrigin)
    },
  }
}

