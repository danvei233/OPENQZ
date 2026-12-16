<script setup>
import { RefreshCw } from 'lucide-vue-next'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'

import { acceptsEmbedMessage, instanceEmbedUrl } from '../lib/instanceEmbed.mjs'
import InstancePage from '../pages/InstancePage.vue'
import Button from './ui/Button.vue'

const props = defineProps({
  api: { type: Object, required: true },
  instanceId: { type: [Number, String], required: true },
  title: { type: String, required: true },
  mode: { type: String, required: true },
  active: Boolean,
  permissions: { type: Array, required: true },
  manageRequest: Object,
})
const emit = defineEmits(['themeChange'])

const frame = ref(null)
const managerOpen = ref(false)
const embedActive = computed(() => props.active && !managerOpen.value)
const status = ref('')
const frameRevision = ref(0)
let url
try {
  url = instanceEmbedUrl(window.location, import.meta.env.VITE_OPENQZ_PORTAL_ORIGIN, import.meta.env.DEV)
}
catch (error) {
  status.value = error.message
}
let ready = false
let loaded = false
let disposed = false
let request
let credential
let expiresAt = 0
let renewTimer
let loadTimer

function post(event, fields = {}) {
  if (ready)
    frame.value?.contentWindow?.postMessage({ type: `openqz:instance-embed:${event}`, ...fields }, url.origin)
}

function scheduleLoadTimeout() {
  clearTimeout(loadTimer)
  if (embedActive.value && !loaded && url) {
    loadTimer = setTimeout(() => {
      status.value = '实例页面加载超时'
    }, 20000)
  }
}

function scheduleRenew() {
  clearTimeout(renewTimer)
  if (embedActive.value && credential && expiresAt > Date.now()) {
    const remaining = expiresAt - Date.now()
    // Avoid issuing credentials in a loop when the parent session is about to end.
    const delay = remaining > 45000 ? remaining - 30000 : remaining + 50
    renewTimer = setTimeout(updateCredential, delay, true)
  }
}

async function updateCredential(renew = false) {
  if (!ready || !embedActive.value || disposed)
    return
  if (request) {
    await request
    return
  }
  const revision = frameRevision.value
  if (renew || !credential || expiresAt < Date.now() + 15000) {
    request = (async () => {
      try {
        const response = await props.api.createInstanceEmbedSession(props.instanceId)
        if (disposed || revision !== frameRevision.value || !ready)
          return
        const expiry = Date.parse(response?.expiresAt)
        if (!response?.token || !Number.isFinite(expiry) || expiry <= Date.now())
          throw new Error('实例会话已失效')
        credential = response.token
        expiresAt = expiry
        status.value = ''
        sendInit()
        scheduleRenew()
      }
      catch (error) {
        if (!disposed && revision === frameRevision.value && ready)
          status.value = error.message
      }
      finally {
        request = undefined
        if (!disposed && revision !== frameRevision.value && ready)
          void updateCredential()
      }
    })()
    await request
    return
  }
  sendInit()
  scheduleRenew()
}

function sendInit() {
  if (credential) {
    post('init', {
      instanceId: String(props.instanceId),
      token: credential,
      mode: props.mode,
      canWrite: props.permissions.includes('instances.write'),
      active: embedActive.value,
    })
  }
}

function receive(event) {
  if (!url || !acceptsEmbedMessage(event, frame.value?.contentWindow, url.origin))
    return
  switch (event.data.type) {
    case 'openqz:instance-embed:ready':
      ready = true
      void updateCredential()
      break
    case 'openqz:instance-embed:loaded':
      loaded = true
      clearTimeout(loadTimer)
      status.value = ''
      break
    case 'openqz:instance-embed:expired':
      if (embedActive.value && credential) {
        credential = undefined
        void updateCredential(true)
      }
      break
    case 'openqz:instance-embed:theme-request':
      if (embedActive.value && credential && (event.data.mode === 'light' || event.data.mode === 'dark'))
        emit('themeChange', event.data.mode)
      break
  }
}

function reload() {
  ready = false
  loaded = false
  credential = undefined
  status.value = ''
  clearTimeout(renewTimer)
  frameRevision.value++
  scheduleLoadTimeout()
}

watch(embedActive, async (active) => {
  if (!active) {
    clearTimeout(renewTimer)
    clearTimeout(loadTimer)
    post('active', { active: false })
    return
  }
  await nextTick()
  if (!embedActive.value)
    return
  scheduleLoadTimeout()
  await updateCredential()
})
watch(() => props.mode, mode => post('theme', { mode }))
watch(() => props.manageRequest, (next) => {
  if (next && props.active)
    managerOpen.value = next.open ?? !managerOpen.value
})
watch(() => props.permissions, () => {
  if (props.active)
    sendInit()
})

onMounted(() => {
  window.addEventListener('message', receive)
  scheduleLoadTimeout()
})
onBeforeUnmount(() => {
  disposed = true
  credential = undefined
  window.removeEventListener('message', receive)
  clearTimeout(renewTimer)
  clearTimeout(loadTimer)
})
</script>

<template>
  <div class="instance-workspace">
    <iframe
      v-if="url"
      v-show="!managerOpen"
      :key="frameRevision"
      ref="frame"
      :src="url.href"
      :title="`云主机 ${title}`"
      referrerpolicy="no-referrer"
      allow="clipboard-read; clipboard-write"
    />
    <div v-if="status && !managerOpen" class="instance-workspace-error" role="alert">
      {{ status }}
      <Button v-if="url" variant="outline" size="sm" @click="reload">
        <RefreshCw />重试
      </Button>
    </div>
    <div v-if="managerOpen && active" class="page-scroll">
      <InstancePage :api="api" :instance-id="instanceId" :permissions="permissions" active @back="managerOpen = false" />
    </div>
  </div>
</template>

<style scoped>
.instance-workspace {
  position: relative;
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
}
.instance-workspace iframe {
  display: block;
  width: 100%;
  flex: 1;
  border: 0;
  background: var(--background);
}
.instance-workspace-error {
  position: absolute;
  top: 24px;
  left: 50%;
  display: flex;
  align-items: center;
  gap: 12px;
  transform: translateX(-50%);
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 8px 12px;
  color: var(--destructive);
  background: var(--card);
}
</style>
