<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { remote } from '../lib/remote'

defineProps<{ zoom: number; dpi: number }>()
const engine = window.oqz
const protocol = { vmconnect: 'Hyper-V', rdp: 'Web RDP', vnc: 'PVE · noVNC', ssh: 'SSH' }[engine.info!.protocol]
const route = ref(engine.route)
const sample = ref<ReturnType<NonNullable<typeof engine.metrics>>>({ decoder: '—' })
const fps = ref('—')
const fit = ref(0)
const clock = ref('')
const rates = ref('采样中')
const received = ref('等待数据')
const frameAge = ref('等待更新')
let lastFrame = 0
let rx = 0, tx = 0
let last: number | undefined, timestamp = 0, timer = 0
function update() {
  if (document.hidden) {
    timestamp = 0
    lastFrame = 0
    frameAge.value = '等待更新'
    last = undefined
    return
  }
  const canvas = document.querySelector<HTMLCanvasElement>('.desktop canvas')
  const now = performance.now()
  route.value = engine.route
  clock.value = new Date().toTimeString().slice(0, 8)
  const data = engine.traffic
  if (data) {
    const elapsed = now - timestamp
    const rate = (bytes: number) => {
      const kbps = bytes * 8 / elapsed
      if (kbps < 1) return `${bytes ? Math.max(1, Math.round(kbps * 125)) : 0} B/s`
      return kbps < 1000 ? `${kbps.toFixed(1)} Kbps` : `${(kbps / 1000).toFixed(2)} Mbps`
    }
    rates.value = timestamp && elapsed > 0 && data.rx >= rx && data.tx >= tx
      ? `↓ ${rate(data.rx - rx)} ↑ ${rate(data.tx - tx)}` : '采样中'
    received.value = data.lastRx ? `${Math.floor((now - data.lastRx) / 1000)} 秒前` : '等待数据'
    rx = data.rx
    tx = data.tx
  }
  try {
    sample.value = engine.metrics?.() ?? { decoder: '—' }
  } catch {
    sample.value = { decoder: '暂时无法读取' }
  }
  const frames = sample.value.frames
  if (frames != null && last != null && frames > last) lastFrame = now
  if (lastFrame) frameAge.value = `${Math.floor((now - lastFrame) / 1000)} 秒前`
  fps.value = frames != null && last != null && frames >= last && now > timestamp
    ? ((frames - last) * 1000 / (now - timestamp)).toFixed(1) : '—'
  timestamp = now
  last = frames
  if (canvas?.width) fit.value = Math.round(canvas.getBoundingClientRect().width * 100 / canvas.width)
}
onMounted(() => {
  timer = window.setInterval(update, 1000)
  update()
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <aside class="remote-stats" aria-label="连接调试信息">
    <strong>{{ protocol }}</strong>
    <b>{{ fps }} FPS</b>
    <span>连接路径</span><span class="path">{{ route || '等待握手' }}</span>
    <span>主控中转</span><span>{{ route === '主控中转' ? '是' : route === '节点直连' ? '否' : '待确认' }}</span>
    <span>画面</span><span>{{ sample.resolution || `${remote.frame.width} × ${remote.frame.height}` }}</span>
    <template v-if="engine.display">
      <span>远端缩放</span><span>{{ dpi }}% · {{ engine.display.dynamic ? '动态' : '固定' }}</span>
    </template>
    <span>本地缩放</span><span>{{ Math.round(zoom * 100) }}% · 显示比例 {{ fit }}%</span>
    <span>图形编码</span><span>{{ sample.codec || '等待画面' }}</span>
    <template v-if="engine.video">
      <span>硬解能力</span><span>{{ engine.video.support() }}</span>
      <span>解码策略</span><span>{{ engine.compatGraphics ? '兼容图形（自动恢复）' : engine.video.preferHardware ? '硬解优先' : '浏览器默认' }}</span>
    </template>
    <span>解码方式</span><span>{{ sample.decoder }}</span>
    <template v-if="sample.acceleration">
      <span>实际加速</span><span>{{ sample.acceleration }}</span>
    </template>
    <template v-if="sample.rtt"><span>往返延迟</span><span>{{ sample.rtt }} ms</span></template>
    <template v-if="sample.kbps"><span>RDP 链路估算</span><span>{{ (sample.kbps / 1000).toFixed(2) }} Mbps</span></template>
    <span>会话实时收发</span><span>{{ rates }}</span>
    <template v-if="sample.frames != null"><span>画面更新</span><span>{{ frameAge }}</span></template>
    <span>最后收包</span><span>{{ received }} · {{ clock }}</span>
  </aside>
</template>

<style scoped>
.remote-stats {
  position: absolute;
  top: max(10px, env(safe-area-inset-top));
  left: 10px;
  z-index: 3;
  pointer-events: none;
  user-select: none;
  background: #0d151fee;
  border: 1px solid #ffffff27;
  border-radius: 10px;
  padding: 10px 12px;
  color: #f7fbff;
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: 4px 14px;
  max-width: min(315px, 92%);
  max-height: calc(100% - 70px);
  overflow: hidden;
  font: 12px/1.4 system-ui;
  font-variant-numeric: tabular-nums;
  text-align: right;
}
.remote-stats :nth-child(odd) { text-align: left; color: #bfcee1 }
.remote-stats b, .path { color: #72eec2 }
.remote-stats span { overflow-wrap: anywhere }
@media (max-width: 780px) { .remote-stats { top: 58px } }
</style>
