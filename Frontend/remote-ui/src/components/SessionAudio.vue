<script setup lang="ts">
import { ref, onMounted, onUnmounted, watch } from 'vue'
const props = defineProps<{ id: string; active: boolean; enabled: boolean }>()
const audio = ref<HTMLAudioElement>()
let stream: MediaStream | null = null
function sync() {
  const el = audio.value
  if (!el) return
  const src = props.active && props.enabled ? stream : null
  if (!src) el.pause()
  if (el.srcObject !== src) el.srcObject = src
  if (src && el.paused) void el.play().catch(() => {})
}
function receive(e: Event) {
  const data = (e as CustomEvent).detail
  if (data?.deviceId !== props.id) return
  if (data.stream === null || data.stream instanceof MediaStream) {
    stream = data.stream
    sync()
  }
}
watch(() => [props.active, props.enabled], sync)
onMounted(() => {
  window.addEventListener('remote-audio', receive)
  window.addEventListener('pointerup', sync)
})
onUnmounted(() => {
  window.removeEventListener('remote-audio', receive)
  window.removeEventListener('pointerup', sync)
  stream = null
})
</script>
<template><audio ref="audio" hidden /></template>
