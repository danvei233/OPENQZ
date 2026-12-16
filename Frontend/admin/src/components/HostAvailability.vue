<script setup>
import { computed, onScopeDispose, ref, watch } from 'vue'
import Feedback from './Feedback.vue'

const props = defineProps({ api: Object, host: Object })
const stats = ref(null)
const error = ref('')
let timer
watch(() => props.host.id, (id, _, cleanup) => {
  let active = true
  async function load() {
    try {
      const result = await props.api.hostAvailability(id)
      if (active) { stats.value = result; error.value = '' }
    }
    catch (e) { if (active) error.value = e.message }
    finally { if (active) timer = setTimeout(load, 30000) }
  }
  load()
  cleanup(() => { active = false; clearTimeout(timer) })
}, { immediate: true })
onScopeDispose(() => clearTimeout(timer))
function duration(seconds) {
  const minutes = Math.floor(seconds / 60)
  if (!minutes) return `${seconds} 秒`
  return `${minutes >= 1440 ? `${Math.floor(minutes / 1440)} 天 ` : ''}${minutes >= 60 ? `${Math.floor(minutes / 60) % 24} 小时 ` : ''}${minutes % 60} 分钟`
}
const current = computed(() => stats.value?.last && stats.value.online === props.host.online && Date.now() / 1000 - stats.value.last < 65)
const rate = p => p.checks ? `${(100 * p.up / p.checks).toFixed(2)}%` : '暂无采样'
function hourTitle(hour, index) {
  const time = new Date((Math.floor(stats.value.last / 3600) + index - 23) * 3600000)
  return `${time.getHours()}:00 · ${rate(hour)} · ${hour.checks} 次采样`
}
</script>
<template>
  <Feedback :error="error" :loading="!stats && !error" />
  <div v-if="stats" class="space-y-4 text-sm">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <strong>{{ host.name }}</strong>
      <span :class="host.online ? 'text-emerald-500' : 'text-destructive'">{{ host.online ? '在线' : '离线' }} · {{ current ? duration(stats.last - stats.since + 30) : '等待采样' }}</span>
    </div>
    <div class="rounded-lg border p-4">
      <div class="flex justify-between"><span>最近 24 个小时</span><span>{{ rate(stats.stats[0]) }}</span></div>
      <div class="my-3 flex gap-1">
        <span v-for="(hour, i) in stats.hours" :key="i" class="h-8 flex-1 rounded-sm" :title="hourTitle(hour, i)" :class="!hour.checks ? 'bg-muted' : hour.up === hour.checks ? 'bg-emerald-500' : hour.up ? 'bg-amber-500' : 'bg-red-500'" />
      </div>
      <div class="flex flex-wrap justify-between gap-2 text-xs text-muted-foreground"><span>绿 · 在线　黄 · 波动　红 · 离线　灰 · 无采样</span><span>每 30 秒采样</span></div>
    </div>
    <div class="grid grid-cols-2 gap-3">
      <div v-for="p in stats.stats" :key="p.days" class="space-y-1 rounded-lg border p-3">
        <p class="text-muted-foreground">近 {{ p.days }} 天</p>
        <p class="text-lg font-semibold tabular-nums">{{ rate(p) }}</p>
        <template v-if="p.checks"><p class="text-xs">在线 {{ duration(p.up * 30) }}</p><p class="text-xs text-muted-foreground">中断 {{ p.incidents }} 次 · 离线 {{ duration((p.checks - p.up) * 30) }}</p></template>
      </div>
    </div>
    <p class="text-xs text-muted-foreground">最近采样：{{ stats.last ? new Date(stats.last * 1000).toLocaleString() : '等待首次采样' }} · 仅统计有采样的时段</p>
  </div>
</template>
