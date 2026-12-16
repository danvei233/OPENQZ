import { createApp, h, shallowRef } from 'vue'
import { createPinia } from 'pinia'
import { installPortalComponents } from './portal-components'
import 'ant-design-vue/dist/reset.css'
import './mmui/styles/global.css'
import MmuiConsole from './mmui/App.vue'
import { createOpenQzAdapter } from './mmui/api/adapters/openqzAdapter'
import { createAdminEmbedSession, embedMessages, parseAdminOrigins } from './admin-instance-embed.mjs'

if (window.parent !== window) {
  const origins = new Set([window.location.origin, ...parseAdminOrigins(__OPENQZ_ADMIN_ORIGINS__)])
  const session = createAdminEmbedSession({ parent: window.parent, origins })
  const state = shallowRef(null)
  const initialLoadFailed = shallowRef(false)
  const loadRevision = shallowRef(0)
  let loaded = false
  const adapter = createOpenQzAdapter({
    mode: 'admin',
    getSession: () => session.current,
    getInstanceId: () => session.current?.instanceId,
    onExpired: (token) => session.notify(embedMessages.expired, token),
    onLoaded: () => {
      if (loaded) return
      loaded = true
      initialLoadFailed.value = false
      session.notify(embedMessages.loaded)
    },
    onInitialLoadFailed: () => {
      if (!loaded) initialLoadFailed.value = true
    },
  })
  window.addEventListener('message', (event) => {
    const next = session.receive(event)
    if (next) {
      if (initialLoadFailed.value && state.value?.token !== next.token) {
        initialLoadFailed.value = false
        loadRevision.value += 1
      }
      state.value = next
    }
  })
  createApp({
    setup() {
      return () => state.value && h(MmuiConsole, {
        key: loadRevision.value,
        portalAdapter: adapter,
        forcedMode: state.value.mode,
        requestTheme: session.requestTheme,
        embedded: true,
        canWrite: state.value.canWrite,
        active: state.value.active,
      })
    },
  }).use(createPinia()).use(installPortalComponents).mount('#app')
  let parentOrigin
  try {
    parentOrigin = window.location.ancestorOrigins?.[0] || new URL(document.referrer).origin
  } catch {
    // Browsers can omit the referring page; fall back to the configured origins.
  }
  session.announce(parentOrigin)
}
