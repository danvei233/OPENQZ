<script setup lang="ts">
import { ref, computed, watch, onUnmounted } from 'vue'
import {
  House,
  Activity,
  Pin,
  PinOff,
  Pointer,
  Mouse,
  X,
  Folder,
  MoreHorizontal,
  Settings,
  Check,
  ChevronDown,
  ChevronLeft,
  PenLine,
  Power,
  WifiOff,
  RefreshCw,
  SquareTerminal,
  Volume2,
} from 'lucide-vue-next'
import { Switch } from '@/components/ui/switch'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import Glyph from './components/Glyph.vue'
import TerminalSession from './components/TerminalSession.vue'
import { remote } from './lib/remote'
import { sessionPolicy } from './lib/keyboardDock'
import { usesTouchInput } from './lib/inputDevice'
import {
  fullscreen,
  installFullscreen,
  fullscreenMessage,
} from './lib/fullscreen'
import AboutRemote from './components/AboutRemote.vue'
import Session from './components/Session.vue'
import ConnectionScreen from './components/ConnectionScreen.vue'
import { newActivityId } from './lib/connection'

import {
  defaults as baseDefaults,
  type Device,
  type RemoteInput,
  type Mode,
} from './lib/session'
// The default affects new connections only. Respect saved per-device choices.
const defaults: Device = { ...baseDefaults, mode: usesTouchInput() ? 'mouse' : 'touch' }
type Page =
  | 'desktop'
  | 'sessions'
  | 'home'
  | 'settings'
  | 'resolution'
  | 'connecting'
  | 'login'
  | 'closed'
  | 'error'
const sessionRefs = new Map<string, InstanceType<typeof Session>>()
function attach(id: string, el: unknown) {
  if (el) sessionRefs.set(id, el as InstanceType<typeof Session>)
  else sessionRefs.delete(id)
}
function thumbnail(el: unknown, id: string) {
  const session = sessionRefs.get(id)
  if (session) session.preview = el instanceof HTMLElement ? el : null
}
const engine = window.oqz
const message = ref(engine.state.message)
const username = ref('Administrator'),
  password = ref('')
const persistenceError = ref(false)
const legacyStorage = () => 'openqz.windows.1.' + engine.info?.protocol
const storage = () => `openqz.remote.v8.${engine.info?.protocol}.${engine.info?.name}`
function prefs(d: Device) {
  const {
    mode,
    audio,
    clipboard,
    showTouches,
    swap,
    resolution,
    scale,
    fontSize,
    dynamic,
    debug,
    autoHideBar,
    preferHardware,
    rdp,
  } = d
  return {
    mode,
    audio,
    clipboard,
    showTouches,
    swap,
    resolution,
    scale,
    fontSize,
    dynamic,
    debug,
    autoHideBar,
    preferHardware,
    rdp,
  }
}
function persist(list: Device[]) {
  if (!list[0]) return
  try {
    localStorage.setItem(storage(), JSON.stringify({ ...prefs(list[0]), displayVersion: 2 }))
    persistenceError.value = false
  } catch {
    persistenceError.value = true
  }
}
function initialFont() {
  try {
    const n = Number(localStorage.getItem('terminal.size'))
    if (Number.isInteger(n) && n >= 8 && n <= 26) return n
  } catch {}
  return innerWidth < 600 ? 10 : 14
}
const defaultFont = initialFont()
const devices = ref<Device[]>([])
const active = ref(''),
  opened = ref<string[]>([])
const sessions = computed(() =>
  devices.value.filter((d) => opened.value.includes(d.id)),
)
const page = ref<Page>('connecting'),
  tab = ref('devices'),
  options = ref(''),
  draft = ref({ ...defaults }),
  returnPage = ref<Page>('home')
const current = computed(() => devices.value.find((d) => d.id === active.value))
const activityId = ref(''),
  custom = ref(false),
  customW = ref('1604'),
  customH = ref('768'),
  expanded = ref(true)
const sizes = [
  'auto',
  '800x600',
  '1024x768',
  '1280x720',
  '1280x800',
  '1366x768',
  '1604x768',
  '1600x900',
  '1920x1080',
  '2560x1440',
  '3840x2160',
]
const valid = computed(() =>
  [customW.value, customH.value].every(
    (n) => Number.isInteger(+n) && +n >= 320 && +n <= 8192,
  ),
)
const attempt = ref(engine.resume ? 1 : 0)
const protocol = ref('')
function bindDevice() {
  const info = engine.info!
  protocol.value = info.protocol
  const ssh = info.protocol === 'ssh'
  const d = { ...defaults, fontSize: defaultFont }
  try {
    const saved = JSON.parse(localStorage.getItem(storage()) ?? localStorage.getItem(legacyStorage()) ?? '{}')
    if (!saved.displayVersion) {
      if (saved.scale === 125) saved.scale = 175
      saved.dynamic = false
    }
    for (const key of Object.keys(prefs(d)))
      if (typeof saved[key] === typeof Reflect.get(d, key))
        Reflect.set(d, key, saved[key])
  } catch {}
  if (![100, 125, 150, 175, 200].includes(d.scale)) d.scale = 175
  if (d.mode !== 'touch') d.mode = 'mouse'
  if (
    !/^\d{3,4}x\d{3,4}$/.test(d.resolution) ||
    d.resolution.split('x').some((v) => +v < 320 || +v > 8192)
  )
    d.resolution = 'auto'
  if (d.fontSize < 8 || d.fontSize > 26) d.fontSize = defaultFont
  d.name = d.host = info.name
  d.protocol = ssh ? 'ssh' : 'rdp'
  d.id = active.value = 'target'
  devices.value = [d]
  if (!ssh) opened.value = [d.id]
  remote.configure(d)
}
function stateChanged() {
  const { phase, message: detail } = engine.state
  message.value = detail
  if (phase === 'desktop' && current.value && !opened.value.length)
    opened.value = [current.value.id]
  page.value = phase
}
function login() {
  if (!username.value.trim() || !password.value) return
  engine.submit(username.value.trim(), password.value)
  password.value = ''
}
window.addEventListener('oq-device', bindDevice)
window.addEventListener('oq-state', stateChanged)
if (engine.info) bindDevice()
stateChanged()
activityId.value = newActivityId()
function cancelConnection() {
  engine.exit()
}
const touchDevice = matchMedia('(pointer:coarse)')
const hoverDevice = matchMedia('(hover: hover) and (pointer: fine)')
const desktopControls = ref(hoverDevice.matches)
function updateControls() {
  desktopControls.value = hoverDevice.matches
}
hoverDevice.addEventListener('change', updateControls)
const immersive = matchMedia('(display-mode: fullscreen)')
const cutout = ref('')
// Keep native resize stable across fullscreen, focus and keyboard swaps.
// Only the explicit overlay comparison takes ownership of the document policy.
const allowOverlay =
  new URLSearchParams(location.search).get('imeMode') === 'overlay'
watch(
  () => Boolean(cutout.value) && page.value === 'desktop',
  (active) => {
    const eligible =
      active &&
      allowOverlay &&
      window.top === window &&
      window.isSecureContext &&
      usesTouchInput()
    const keyboard = (
      navigator as Navigator & {
        virtualKeyboard?: { overlaysContent?: boolean }
      }
    ).virtualKeyboard
    sessionPolicy.set(eligible, keyboard)
  },
  { immediate: true, flush: 'sync' },
)
function updateSafeArea() {
  const mobile = touchDevice.matches || navigator.maxTouchPoints > 0
  const landscape =
    window.screen.orientation?.type.startsWith('landscape') ??
    window.screen.width > window.screen.height
  cutout.value =
    mobile && (fullscreen.value || immersive.matches)
      ? landscape
        ? 'cutout-landscape'
        : 'cutout-portrait'
      : ''
}
watch(fullscreen, updateSafeArea, { immediate: true })
window.addEventListener('resize', updateSafeArea)
window.addEventListener('oq-viewport', updateSafeArea)
window.screen.orientation?.addEventListener('change', updateSafeArea)
immersive.addEventListener('change', updateSafeArea)
const release = installFullscreen(
  () =>
    page.value === 'connecting' ||
    page.value === 'desktop' ||
    page.value === 'sessions' ||
    page.value === 'home',
)
let audioContext: AudioContext | undefined
const soundError = ref('')
async function testSound() {
  try {
    const context = (audioContext ??= new AudioContext())
    await context.resume()
    const osc = context.createOscillator(),
      gain = context.createGain(),
      t = context.currentTime
    osc.frequency.setValueAtTime(523, t)
    osc.frequency.setValueAtTime(659, t + 0.14)
    gain.gain.setValueAtTime(0, t)
    gain.gain.linearRampToValueAtTime(0.1, t + 0.025)
    gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.52)
    osc.connect(gain).connect(context.destination)
    osc.start(t)
    osc.stop(t + 0.54)
    soundError.value = ''
  } catch {
    soundError.value = 'Audio playback unavailable'
  }
}
function name(d: Device) {
  return d.name || d.host
}
function format(res: string) {
  return res === 'auto' ? '首次适配 · 全屏重测' : res.replace('x', ' x ')
}
function home() {
  options.value = ''
  page.value = 'home'
}
function overview() {
  tab.value = 'devices'
  page.value = 'sessions'
}
function resume(d: Device) {
  active.value = d.id
  page.value = 'desktop'
  options.value = ''
}
function connect(d: Device, reconnecting = false) {
  if (reconnecting) engine.reopen()
  else resume(d)
}
function disconnect(_id?: string) {
  engine.exit()
}
function mode(m: Mode) {
  if (current.value) {
    current.value.mode = m
    page.value = 'desktop'
  }
}
function edit(d: Device) {
  options.value = ''
  returnPage.value = page.value
  draft.value = { ...d }
  settingsError.value = ''
  if (protocol.value === 'rdp') engine.settings?.edit(true)
  page.value = 'settings'
}
const settingsError = ref('')
// Keep the original FreeRDP controls and their event handlers across subpages.
const nativePanel = document.getElementById('sessionPanel') as HTMLDetailsElement | null
const nativeParent = nativePanel?.parentElement
function mountPanel(target: unknown) {
  if (!nativePanel) return
  if (target instanceof HTMLElement) {
    target.append(nativePanel)
    nativePanel.open = true
  } else nativeParent?.append(nativePanel)
}
function cancelSettings() {
  if (protocol.value === 'rdp') engine.settings?.edit(false)
  page.value = returnPage.value
}
function save() {
  const d = draft.value,
    prev = current.value!
  let usbChanged = false
  if (protocol.value === 'rdp' && engine.settings) {
    if (!engine.settings.valid()) {
      settingsError.value = '请至少启用一种浏览器支持的视频编码。'
      return
    }
    try {
      usbChanged = engine.settings.commitUsb()
    } catch {
      settingsError.value = '浏览器无法暂存所选 USB 设备，请允许会话存储后再试。'
      return
    }
    d.rdp = engine.settings.read()
    engine.settings.apply(d.rdp)
  }
  const restart =
    (engine.video && prev.preferHardware !== d.preferHardware) ||
    protocol.value === 'rdp' && (usbChanged || JSON.stringify(prev.rdp) !== JSON.stringify(d.rdp) ||
    (['audio', 'clipboard', 'dynamic', 'resolution', 'scale'] as const).some(
      (k) => prev[k] !== d[k],
    ))
  devices.value = [{ ...d }]
  persist(devices.value)
  if (restart) engine.reopen()
  else page.value = returnPage.value
}
function closeTerminal(id: string) {
  disconnect(id)
}
function display() {
  custom.value = !sizes.includes(draft.value.resolution)
  if (custom.value)
    [customW.value, customH.value] = draft.value.resolution.split('x')
  page.value = 'resolution'
}
function applySize() {
  if (custom.value && !draft.value.dynamic) {
    if (!valid.value) return
    draft.value.resolution = customW.value + 'x' + customH.value
  }
  page.value = 'settings'
}
function send(deviceId: string, event: RemoteInput) {
  remote.input(event).catch((e) => sessionRefs.get(deviceId)?.notice(e.message))
}
watch(devices, persist, { deep: true })
function escape(e: KeyboardEvent) {
  if (e.key !== 'Escape' || e.defaultPrevented || document.querySelector('dialog[open]')) return
  if (page.value === 'resolution') page.value = 'settings'
  else if (page.value === 'settings') page.value = returnPage.value
  else if (page.value === 'sessions') page.value = 'desktop'
  else if (page.value === 'home' && opened.value.length) page.value = 'desktop'
  else if (page.value === 'connecting') cancelConnection()
}
window.addEventListener('keydown', escape)
onUnmounted(() => {
  hoverDevice.removeEventListener('change', updateControls)
  sessionPolicy.set(false)
  release()
  window.removeEventListener('resize', updateSafeArea)
  window.removeEventListener('oq-viewport', updateSafeArea)
  window.screen.orientation?.removeEventListener('change', updateSafeArea)
  immersive.removeEventListener('change', updateSafeArea)
  void audioContext?.close()
  window.removeEventListener('oq-state', stateChanged)
  window.removeEventListener('oq-device', bindDevice)
  window.removeEventListener('keydown', escape)
})
function secureAttention() {
  page.value = 'desktop'
  send(active.value, { type: 'key', key: 'Del', modifiers: ['Ctrl', 'Alt'] })
}
function files() {
  page.value = 'desktop'
  document.getElementById('tbFiles')?.click()
}
function togglePin(d: Device) {
  d.autoHideBar = !d.autoHideBar
  persist(devices.value)
}
function chooseResolution(s: string) {
  draft.value.resolution = s
  custom.value = false
}
</script>
<template>
  <main :class="cutout">
    <div
      class="notice fullscreenMessage"
      v-if="fullscreenMessage"
      role="status"
    >
      {{ fullscreenMessage }}
    </div>
    <div v-if="persistenceError" class="notice storage-error" role="alert">
      浏览器无法保存设置，本次更改仅在当前页面有效。
      <button @click="persist(devices)">重试</button>
      <button @click="persistenceError = false" aria-label="关闭提示">
        <X :size="16" />
      </button>
    </div>
    <TerminalSession
      v-for="d in sessions.filter((d) => d.protocol === 'ssh')"
      :key="d.id"
      v-show="page === 'desktop' && d.id === active"
      :device="d"
      :visible="page === 'desktop' && d.id === active"
      @home="home"
      @switcher="overview"
      @close="closeTerminal(d.id)"
      @font="d.fontSize = $event"
    />
    <Session
      :mobile-fullscreen="fullscreen || !!cutout"
      :desktop-controls="desktopControls"
      :can-upload="desktopControls && protocol === 'rdp'"
      @pin="togglePin(d)"
      @upload="files"
      v-for="d in sessions.filter((d) => d.protocol === 'rdp')"
      :style="{ visibility: page === 'desktop' ? 'visible' : 'hidden' }"
      :key="d.id"
      :device="d"
      :visible="page === 'desktop' && d.id === active"
      @switcher="overview"
      :ref="(el) => attach(d.id, el)"
      @remote="send(d.id, $event)"
    />
    <section class="overview" v-if="page === 'sessions'">
      <header>
        <button aria-label="主页" title="主页" @click="home"><House /></button>
        <button
          v-if="current?.protocol !== 'ssh'"
          aria-label="直接触控"
          title="直接触控"
          :class="{ blue: current?.mode === 'touch' }"
          @click="mode('touch')"
        >
          <Pointer />
        </button>
        <button
          v-if="current?.protocol !== 'ssh'"
          aria-label="悬浮鼠标"
          title="悬浮鼠标"
          :class="{ blue: current?.mode === 'mouse' }"
          @click="mode('mouse')"
        >
          <Mouse />
        </button>
        <Tabs v-model="tab"
          ><TabsList
            ><TabsTrigger value="devices">设备</TabsTrigger
            ><TabsTrigger value="apps">工具</TabsTrigger></TabsList
          ></Tabs
        >
        <Button variant="ghost" class="done" @click="page = 'desktop'"
          >完成</Button
        >
      </header>
      <div class="tray">
        <template v-if="tab === 'devices'">
          <div
            v-for="d in sessions"
            :key="d.id"
            class="thumb"
            :class="{ current: active === d.id }"
          >
            <button
              class="thumbFace"
              @click="resume(d)"
              @contextmenu.prevent="edit(d)"
            >
              <div v-if="d.protocol === 'ssh'" class="preview terminalCard">
                <SquareTerminal :size="32" />
              </div>
              <div v-else class="preview">
                <div
                  aria-hidden="true"
                  inert
                  :ref="(el) => thumbnail(el, d.id)"
                ></div>
              </div>
              <span>{{ name(d) }}</span>
            </button>
            <button
              class="editThumb"
              :aria-label="'修改 ' + name(d) + ' 的设置'"
              title="修改设置"
              @click.stop="edit(d)"
            >
              <PenLine :size="16" /> 编辑
            </button>
            <button
              class="closeThumb"
              aria-label="断开设备"
              @click="disconnect(d.id)"
            >
              <X :size="18" />
            </button></div
        ></template>
        <div class="session-actions" v-else-if="current">
          <button @click="edit(current)"><Settings />会话设置</button>
          <button
            v-if="protocol !== 'ssh'"
            @click="secureAttention"
          >
            Ctrl + Alt + Del
          </button>
          <button v-if="protocol === 'rdp' && current.clipboard" @click="files">
            <Folder />发送文件
          </button>
          <button @click="engine.reopen()"><RefreshCw />重新连接</button>
          <button
            v-if="protocol !== 'ssh' && engine.canRetry && engine.info?.direct"
            @click="engine.reopen(engine.route === '节点直连' ? 'relay' : 'direct')"
          >
            <RefreshCw />{{ engine.route === '节点直连' ? '通过主控中转重连' : '尝试节点直连' }}
          </button>
          <small
            >{{
              protocol === 'vmconnect' ? 'Hyper-V' : protocol.toUpperCase()
            }}
            · {{ engine.route }}</small
          >
        </div>
      </div>
      <footer>
        <div class="session-toggles" v-if="current && current.protocol !== 'ssh'">
          <Button v-if="engine.metrics" variant="ghost"
            :aria-pressed="current.debug" @click="current.debug = !current.debug">
            <Activity :size="18" />{{ current.debug ? '关闭调试信息' : '显示调试信息' }}
          </Button>
          <Button v-if="desktopControls" variant="ghost"
            :aria-pressed="!current.autoHideBar"
            :title="current.autoHideBar ? '固定顶部工具栏' : '取消固定顶部工具栏'"
            @click="togglePin(current)">
            <component :is="current.autoHideBar ? PinOff : Pin" :size="18" />
            工具栏：{{ current.autoHideBar ? '自动隐藏' : '已固定' }}
          </Button>
        </div>
        <Button variant="ghost" @click="disconnect()">断开连接</Button>
      </footer>
    </section>
    <section
      class="home sheet"
      v-else-if="page === 'home'"
      :inert="page !== 'home'"
      @click="options = ''"
    >
      <div class="homeTop">
        <h1>设备</h1>
        <AboutRemote />
        <button v-if="sessions.length" aria-label="返回会话" @click="overview">
          <Glyph name="win" :size="22" /></button
        ><button aria-label="设置" @click="edit(current || devices[0])">
          <Settings />
        </button>
      </div>
      <button class="category" @click="expanded = !expanded">
        <ChevronDown :class="{ collapsed: !expanded }" />PCs &amp; SSH
      </button>
      <div class="cards" v-if="expanded">
        <div class="pc" v-for="d in devices" :key="d.id">
          <button
            class="pcFace"
            @click="connect(d)"
            @contextmenu.prevent.stop="options = d.id"
          >
            <div v-if="d.protocol === 'ssh'" class="wallpaper terminalCard">
              <SquareTerminal :size="36" :stroke-width="1.6" />
            </div>
            <div v-else class="wallpaper" :class="{ offline: d.offline }">
              <WifiOff v-if="d.offline" :size="30" />
            </div>
            <div class="pcName">
              <strong>{{ name(d) }}</strong><span
                >{{
                  protocol === 'vmconnect' ? 'Hyper-V' : protocol.toUpperCase()
                }}
                · {{ engine.route }}</span
              >
            </div>
          </button>
          <button class="editCard" :aria-label="'编辑 ' + name(d) + ' 的设置'" @click.stop="edit(d)">
            <PenLine :size="16"/>编辑
          </button>
          <button
            aria-label="更多选项"
            class="more"
            @click.stop="options = options === d.id ? '' : d.id"
          >
            <MoreHorizontal />
          </button>
          <div class="pcMenu" v-if="options === d.id">
            <button @click="edit(d)"><PenLine />设置</button>
            <button
              v-if="opened.includes(d.id) && d.protocol === 'rdp'"
              @click="connect(d, true)"
            >
              <RefreshCw />重新连接
            </button>
            <button v-if="opened.includes(d.id)" @click="disconnect(d.id)">
              <Power />断开连接
            </button>
          </div>
        </div>
      </div>
    </section>
    <section v-else-if="page === 'settings'" class="settings sheet">
      <header>
        <Button variant="ghost" aria-label="取消" @click="cancelSettings"
          ><X
        /></Button>
        <h1>会话设置</h1>
        <Button variant="ghost" @click="save">保存</Button>
      </header>
      <div class="formBody">
        <label v-if="engine.metrics" class="settingLine">
          <Activity :size="17" />显示调试信息<Switch v-model="draft.debug" aria-label="显示调试信息" />
        </label>
        <label>当前设备<Input :model-value="draft.host" readonly /></label>
        <template v-if="draft.protocol === 'rdp'"
          ><h2>输入</h2>
          <label v-if="desktopControls" class="settingLine">
            自动隐藏顶部工具栏
            <Switch v-model="draft.autoHideBar" aria-label="自动隐藏顶部工具栏" />
          </label>
          <button class="settingLine" @click="draft.mode = 'touch'">
            <Pointer />直接触控<Check v-if="draft.mode === 'touch'" />
          </button>
          <button class="settingLine" @click="draft.mode = 'mouse'">
            <Mouse />悬浮鼠标<Check v-if="draft.mode === 'mouse'" />
          </button>
          <label class="settingLine"
            >显示触控位置<Switch
              v-model="draft.showTouches"
              aria-label="显示触控位置"
          /></label>
          <label class="settingLine"
            >交换鼠标左右键<Switch
              v-model="draft.swap"
              aria-label="交换鼠标左右键"
          /></label>
          <template v-if="protocol === 'rdp'"
            ><h2>音频重定向</h2>
            <label class="settingLine"
              >播放远程声音<Switch
                aria-label="播放远程声音"
                v-model="draft.audio"
            /></label>
            <button v-if="draft.audio" class="soundTest" @click="testSound">
              <Volume2 :size="16" /> 测试声音
            </button>
            <small v-if="soundError">{{ soundError }}</small></template
          >
        </template>
        <template v-else>
          <h2>终端</h2>
          <label class="settingLine fontSetting">
            字号
            <select v-model.number="draft.fontSize" aria-label="字号">
              <option v-for="n in 19" :key="n" :value="n + 7">
                {{ n + 7 }} px
              </option>
            </select>
          </label>
        </template>
        <label
          v-if="protocol === 'rdp' || protocol === 'ssh'"
          class="settingLine"
          >剪贴板<Switch v-model="draft.clipboard" aria-label="Clipboard"
        /></label>
        <template v-if="protocol === 'rdp'"
          ><h2>显示</h2>
          <label class="settingLine"
            >动态分辨率<Switch aria-label="动态分辨率" v-model="draft.dynamic"
          /></label>
          <button class="displayChoice" @click="display">
            自定义显示分辨率<span
              >{{ draft.dynamic ? '跟随窗口' : format(draft.resolution) }},
              {{ draft.scale }}% 缩放</span
            >
          </button>
        </template>
        <template v-if="engine.video">
          <h2>图形解码</h2>
          <label class="settingLine">优先硬件解码
            <Switch v-model="draft.preferHardware" aria-label="优先硬件解码" />
          </label>
          <p class="sshInfo">浏览器报告支持：{{ engine.video.support() }}。远端使用位图编码时仍由软件解码。更改后保存会重新连接。</p>
        </template>
        <div v-if="protocol === 'rdp'" :ref="mountPanel" class="rdp-options" />
        <p v-if="settingsError" role="alert" class="notice">{{ settingsError }}</p>
        <p v-if="protocol === 'rdp'" class="sshInfo">
          分辨率、缩放或重定向、编码选项更改后，保存时会重新连接。
        </p>
      </div>
    </section>
    <section v-else-if="page === 'resolution'" class="settings sheet">
      <header>
        <Button variant="ghost" @click="page = 'settings'" aria-label="返回"
          ><ChevronLeft
        /></Button>
        <h1>显示</h1>
        <Button
          variant="ghost"
          :disabled="!draft.dynamic && custom && !valid"
          @click="applySize"
          >完成</Button
        >
      </header>
      <div class="formBody">
        <h2>缩放</h2>
        <div class="scale">
          <button
            v-for="n in [100, 125, 150, 175, 200]"
            :key="n"
            :class="{ checked: draft.scale === n }"
            @click="draft.scale = n"
          >
            {{ n }}%
          </button>
        </div>
        <h2>分辨率</h2>
        <label class="settingLine"
          >动态分辨率<Switch aria-label="动态分辨率" v-model="draft.dynamic"
        /></label>
        <template v-if="!draft.dynamic">
          <button
            class="settingLine"
            v-for="s in sizes"
            :key="s"
            @click="chooseResolution(s)"
          >
            {{ format(s) }}<Check v-if="draft.resolution === s && !custom" />
          </button>
          <button class="settingLine" @click="custom = true">
            自定义<Check v-if="custom" />
          </button>
          <div class="dimensions" v-if="custom">
            <Input aria-label="Width" type="number" v-model="customW" /> ×
            <Input aria-label="Height" type="number" v-model="customH" />
          </div>
          <small v-if="custom && !valid"
            >请输入 320 到 8192 之间的整数。</small
          ></template
        >
      </div>
    </section>
    <section v-else-if="page === 'login'" class="settings sheet">
      <header>
        <Button variant="ghost" @click="disconnect()"><X /></Button>
        <h1>{{ current?.name }} · Windows</h1>
      </header>
      <form class="formBody" @submit.prevent="login">
        <label
          >系统账户<Input autocomplete="username" required v-model="username"
        /></label>
        <label
          >系统密码<Input
            type="password"
            autocomplete="current-password"
            required
            v-model="password"
        /></label>
        <p v-if="message" role="alert">{{ message }}</p>
        <Button type="submit" class="connect-button">连接</Button>
      </form>
    </section>
    <section
      v-else-if="page === 'error' || page === 'closed'"
      class="error sheet"
    >
      <div>
        <h1>{{ page === 'closed' ? '连接已断开' : '无法连接' }}</h1>
        <p role="alert">{{ message }}</p>
        <Button v-if="engine.canRetry" variant="ghost" @click="engine.reopen()"
          >重新连接</Button
        >
        <Button variant="ghost" @click="disconnect()">关闭</Button>
      </div>
    </section>
    <ConnectionScreen
      v-if="page === 'connecting'"
      :attempt="attempt"
      :activity-id="activityId"
      :status="message"
      @cancel="cancelConnection"
    />
  </main>
</template>
