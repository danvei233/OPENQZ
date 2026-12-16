import { computed, onActivated, onMounted, ref, watch } from 'vue'

export function useAdminAccess(api, active) {
  const actor = ref(null)
  const accessError = ref('')
  const effective = computed(() => new Set(actor.value?.effectivePermissions ?? []))
  const can = permission => effective.value.has(permission)
  const canGrant = permissions => (permissions ?? []).every(can)
  let pending

  function refreshAccess() {
    pending ||= load().finally(() => {
      pending = null
    })
    return pending
  }

  async function load() {
    try {
      actor.value = await api.me()
      accessError.value = ''
    }
    catch (failure) {
      actor.value = null
      accessError.value = failure.message
    }
  }

  function refreshIfActive() {
    if (active())
      refreshAccess()
  }

  onMounted(refreshIfActive)
  onActivated(refreshIfActive)
  watch(active, refreshIfActive)
  return { actor, accessError, refreshAccess, can, canGrant }
}
