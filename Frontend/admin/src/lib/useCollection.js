import { onActivated, onMounted, ref, watch } from 'vue'

export function useCollection(load, active) {
  const rows = ref([])
  const loading = ref(false)
  const error = ref('')

  async function refresh() {
    if (loading.value)
      return
    loading.value = true
    error.value = ''
    try {
      rows.value = await load() ?? []
    }
    catch (failure) { error.value = failure.message }
    finally { loading.value = false }
  }

  onMounted(() => {
    if (active())
      refresh()
  })
  onActivated(() => {
    if (active())
      refresh()
  })
  watch(active, (visible) => {
    if (visible)
      refresh()
  })
  return { rows, loading, error, refresh }
}
