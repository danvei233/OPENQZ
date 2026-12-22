import { computed, ref, shallowRef, watch } from 'vue'

export const systemUpdateKey = Symbol('system-update')

export function useSystemUpdate(api, permissions, reload = () => window.location.reload()) {
  const status = shallowRef(null)
  const pending = ref('')
  const error = ref('')
  const canRead = computed(() => permissions.value?.includes('settings.read'))
  const canWrite = computed(() => canRead.value && permissions.value.includes('settings.write'))
  const running = computed(() => {
    const phase = status.value?.task?.phase
    return !!phase && !['success', 'failed', 'reverted'].includes(phase)
  })
  let timer
  let lastRead = 0
  let session = 0

  function schedule(delay) {
    clearTimeout(timer)
    timer = setTimeout(refresh, delay)
  }

  // Only one request may replace the shared snapshot. Never retry a POST on disconnect.
  async function request(action, fetchStatus) {
    if (!canRead.value || pending.value || (action !== 'read' && (!canWrite.value || running.value)))
      throw new Error('暂时无法执行该操作，请刷新状态后重试。')
    const owner = session
    const wasRunning = running.value
    clearTimeout(timer)
    pending.value = action
    try {
      const result = await fetchStatus()
      if (owner !== session)
        return
      if (action === 'enroll')
        return result
      status.value = result
      error.value = ''
      lastRead = Date.now()
      if ((wasRunning || action === 'install' || action === 'rollback') && result.task?.phase === 'success')
        reload()
      return result
    }
    finally {
      if (owner === session) {
        pending.value = ''
        schedule(running.value || status.value?.checking ? 2000 : 300000)
      }
    }
  }

  async function refresh() {
    if (!canRead.value || pending.value)
      return
    const owner = session
    try {
      await request('read', api.systemUpdate)
    }
    catch (failure) {
      if (owner !== session)
        return
      error.value = running.value ? '暂时无法连接管理服务，正在重试…' : failure.message
      schedule(running.value ? 3000 : 30000)
    }
  }

  function refreshIfStale() {
    if (!status.value || Date.now() - lastRead > 15000)
      refresh()
  }

  watch(permissions, (_, __, onCleanup) => {
    status.value = null
    pending.value = error.value = ''
    onCleanup(() => {
      ++session
      clearTimeout(timer)
    })
    refresh()
  }, { immediate: true })

  return { status, pending, error, running, canWrite, refresh, refreshIfStale, request }
}
