<script setup lang="ts">
import {
  ref,
  computed,
  watch,
  nextTick,
  onMounted,
  onUnmounted,
  reactive,
} from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ChevronRight,
  ChevronDown,
  ChevronUp,
  RotateCw,
  Search,
  Minus,
  Square,
  Copy,
  X,
  CheckSquare,
  Scissors,
  Pin,
  Volume2,
  Monitor,
  MessageSquare,
  AlignJustify,
  Columns2,
} from 'lucide-vue-next'
import Glyph from './Glyph.vue'
import { nav, fileSystem, file, folder } from '../lib/files'
import { limit, type Point, type ScrollArea } from '../lib/session'
const props = defineProps<{
  width: number
  height: number
  clipboard: boolean
}>()
const emit = defineEmits<{ notice: [string] }>()
const root = ref<HTMLElement>(),
  list = ref<HTMLElement>()
const files = reactive(fileSystem()),
  path = ref('vhd'),
  prev: string[] = [],
  forward: string[] = []
const selection = ref<string[]>(['windows2022.vhdx']),
  hover = ref('debian12.5.vhdx')
const query = ref(''),
  editing = ref(''),
  editValue = ref(''),
  replaceText = ref(false)
const showExplorer = ref(true),
  maximize = ref<boolean>(),
  full = computed(
    () => maximize.value ?? (props.width < 990 || props.height < 548),
  )
const winOffset = ref({ x: 0, y: 0 }),
  start = ref(false),
  popup = ref(''),
  context = ref<Point>(),
  ghost = ref<Point>(),
  dir = ref(1),
  sort = ref(''),
  ribbon = ref('主页'),
  compact = ref(false)
const now = ref(new Date()),
  tick = window.setInterval(() => (now.value = new Date()), 15000)
onUnmounted(() => clearInterval(tick))
const rows = computed(() => {
  const v = (files[path.value] || []).filter((f) =>
    f.name.toLowerCase().includes(query.value.toLowerCase()),
  )
  const k = sort.value as keyof ReturnType<typeof file>
  return k
    ? v.sort(
        (a, b) =>
          dir.value * a[k].localeCompare(b[k], 'zh-CN', { numeric: true }),
      )
    : v
})
const selected = computed(() =>
  rows.value.find((f) => selection.value.includes(f.name)),
)
const crumb = computed(() =>
  path.value === '此电脑'
    ? ['此电脑']
    : ['vhd', 'LogInfo', 'pingbot', 'bak1104010214'].includes(path.value)
      ? ['此电脑', '母鸡系统盘 (C:)', path.value]
      : ['此电脑', path.value],
)
const menu = computed(() =>
  selected.value
    ? ['打开', '复制', '粘贴', '删除', '重命名', '属性']
    : ['刷新', '粘贴', '新建文件夹', '属性'],
)
function go(p: string, add = true) {
  if (add && p !== path.value) {
    prev.push(path.value)
    forward.length = 0
  }
  path.value = p
  files[p] ??= []
  query.value = ''
  selection.value = []
  editing.value = ''
  showExplorer.value = true
  start.value = false
  if (list.value) list.value.scrollTo(0, 0)
}
function historyNav(back: boolean) {
  const p = (back ? prev : forward).pop()
  if (p) {
    ;(back ? forward : prev).push(path.value)
    go(p, false)
  }
}
function select(n: string, mods: string[] = []) {
  if (mods.includes('Ctrl'))
    selection.value = selection.value.includes(n)
      ? selection.value.filter((v) => v !== n)
      : [...selection.value, n]
  else if (mods.includes('Shift') && selected.value) {
    const a = rows.value.indexOf(selected.value),
      b = rows.value.findIndex((f) => f.name === n)
    selection.value = rows.value
      .slice(Math.min(a, b), Math.max(a, b) + 1)
      .map((f) => f.name)
  } else selection.value = [n]
}
function edit(type: string) {
  editing.value = type
  editValue.value =
    type === 'rename'
      ? selected.value?.name || ''
      : type === 'search'
        ? query.value
        : crumb.value.join(' / ')
  replaceText.value = true
}
function commit() {
  const n = editValue.value.trim()
  if (
    editing.value === 'rename' &&
    selected.value &&
    n &&
    !files[path.value].some((f) => f.name === n)
  ) {
    selected.value.name = n
    selection.value = [n]
  }
  if (editing.value === 'address' && n)
    go(n.replaceAll('\\', '/').split('/').pop()!.trim())
  editing.value = ''
}
let localText = '',
  clones: ReturnType<typeof file>[] = [],
  deleted: ReturnType<typeof file>[] = []
async function copy() {
  clones = rows.value.filter((f) => selection.value.includes(f.name))
  localText = editing.value ? editValue.value : selection.value.join('\n')
  if (!localText) return
  if (props.clipboard && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(localText)
      emit('notice', '已复制到剪贴板')
      return
    } catch {}
  }
  emit('notice', '已复制到会话')
}
async function paste() {
  let v = localText
  if (props.clipboard && navigator.clipboard) {
    try {
      v = await navigator.clipboard.readText()
    } catch {
      if (!v) emit('notice', '请允许浏览器访问剪贴板')
    }
  }
  if (!v) return
  if (editing.value) {
    typeText(v)
    return
  }
  if (v === localText && clones.length) {
    for (const f of clones)
      files[path.value].push({ ...f, name: unique(f.name + ' - 副本') })
  } else {
    edit('search')
    typeText(v)
  }
}
function unique(n: string) {
  let s = n,
    i = 2
  while (files[path.value].some((f) => f.name === s)) {
    s = n + ' (' + i + ')'
    i++
  }
  return s
}
function action(a: string) {
  context.value = undefined
  start.value = false
  switch (a) {
    case '打开':
      if (selected.value) {
        const f = selected.value
        if (['folder', 'drive'].includes(f.icon) && f.kind !== '硬盘映像文件')
          go(f.name)
        else popup.value = f.name
      }
      break
    case '复制':
      void copy()
      break
    case '粘贴':
      void paste()
      break
    case '剪切':
      void copy()
      action('删除')
      break
    case '重命名':
      if (selected.value) edit('rename')
      break
    case '刷新':
      hover.value = ''
      emit('notice', '已刷新')
      break
    case '新建文件夹': {
      const n = unique('新建文件夹')
      files[path.value].unshift(folder(n))
      query.value = ''
      select(n)
      edit('rename')
      if (list.value) list.value.scrollTo(0, 0)
      break
    }
    case '删除':
      deleted = files[path.value].filter((f) =>
        selection.value.includes(f.name),
      )
      files[path.value] = files[path.value].filter(
        (f) => !selection.value.includes(f.name),
      )
      selection.value = []
      break
    case '全部选择':
      selection.value = rows.value.map((f) => f.name)
      break
    case '全部取消':
      selection.value = []
      break
    case '反向选择':
      selection.value = rows.value
        .filter((f) => !selection.value.includes(f.name))
        .map((f) => f.name)
      break
    case '上一级':
      go(crumb.value.at(-2) || '此电脑')
      break
    case '移动到':
    case '复制到':
      if (selected.value) {
        files['桌面'].push({ ...selected.value })
        if (a === '移动到') action('删除')
        emit('notice', '已' + a + '桌面')
      }
      break
    case '固定到':
      if (selected.value) emit('notice', '已固定到快速访问')
      break
    default:
      popup.value = a
  }
}
function typeText(text: string) {
  if (!editing.value) edit('search')
  editValue.value = (replaceText.value ? '' : editValue.value) + text
  replaceText.value = false
  if (editing.value === 'search') {
    query.value = editValue.value
    selection.value = []
  }
}
function key(k: string, mods: string[] = []) {
  const ctrl = mods.includes('Ctrl'),
    low = k.toLowerCase()
  if (mods.includes('Win') && low === 'e') {
    go('此电脑')
    return
  }
  if (k === 'Win' || k === 'Meta') {
    start.value = !start.value
    return
  }
  if (k === 'Esc' || k === 'Escape') {
    popup.value = ''
    start.value = false
    context.value = undefined
    editing.value = ''
    query.value = ''
    return
  }
  if (k === 'Enter') {
    if (popup.value) popup.value = ''
    else if (editing.value) commit()
    else action('打开')
    return
  }
  if (ctrl) {
    if (low === 'a') {
      if (editing.value) replaceText.value = true
      else action('全部选择')
    } else if (low === 'c') action('复制')
    else if (low === 'v') action('粘贴')
    else if (low === 'x') action('剪切')
    else if (low === 'f') edit('search')
    else if (low === 'l') edit('address')
    else if (low === 'z') {
      files[path.value].push(...deleted)
      deleted = []
    } else emit('notice', mods.join(' + ') + ' + ' + k)
    return
  }
  if (mods.includes('Alt') && k === 'ArrowLeft') return historyNav(true)
  if (k === 'Backspace' || k === 'Delete' || k === 'Del') {
    if (editing.value) {
      editValue.value = replaceText.value ? '' : editValue.value.slice(0, -1)
      typeText('')
    } else if (k === 'Backspace') historyNav(true)
    else action('删除')
    return
  }
  if (k === 'F2') return action('重命名')
  if (k === 'F5') return action('刷新')
  if (k === 'F3') return edit('search')
  if (k === 'Tab')
    return edit(editing.value === 'address' ? 'search' : 'address')
  const i = rows.value.findIndex((f) => selection.value.includes(f.name))
  const targets: Record<string, number> = {
    ArrowUp: i - 1,
    ArrowDown: i + 1,
    ArrowLeft: i - 1,
    ArrowRight: i + 1,
    Home: 0,
    End: rows.value.length - 1,
    PgUp: i - 10,
    PgDn: i + 10,
    PageUp: i - 10,
    PageDown: i + 10,
  }
  if (k in targets && rows.value.length) {
    const j = limit(targets[k], 0, rows.value.length - 1)
    select(rows.value[j].name, mods)
    nextTick(() => {
      // Never scroll the transformed outer desktop or the page into view.
      const rows = list.value,
        item = rows?.children[j] as HTMLElement | undefined
      if (!rows || !item) return
      const top = item.offsetTop,
        bottom = top + item.offsetHeight
      if (top < rows.scrollTop) rows.scrollTop = top
      else if (bottom > rows.scrollTop + rows.clientHeight)
        rows.scrollTop = bottom - rows.clientHeight
    })
    return
  }
  if (k.length === 1 && !mods.includes('Alt'))
    typeText(mods.includes('Shift') ? k.toUpperCase() : k)
  else emit('notice', [...mods, k].join(' + '))
}
function target(p: Point) {
  const el = root.value!
  const r = el.getBoundingClientRect()
  return document
    .elementsFromPoint(
      r.left + (p.x * r.width) / props.width,
      r.top + (p.y * r.height) / props.height,
    )
    .find((e) => el.contains(e) && (e as HTMLElement).dataset?.act) as
    HTMLElement | undefined
}
// File Explorer's detail rows span the entire list. Hit-test the glyphs
// separately so the whitespace between labels can start a marquee.
function emptyAt(p: Point, node = target(p)) {
  const host = list.value
  if (!host || !node || !host.contains(node)) return false
  if (node === host) return true
  if (!node.dataset.row) return false
  const bounds = root.value!.getBoundingClientRect()
  const x = bounds.left + (p.x * bounds.width) / props.width
  const range = document.createRange()
  for (const cell of node.children) {
    range.selectNodeContents(cell)
    for (const box of range.getClientRects())
      if (x >= box.left - 2 && x <= box.right + 2) return false
  }
  return true
}
const box = ref<{ left: number; top: number; width: number; height: number }>()
let marquee:
  | { start: Point; original: string[]; add: boolean; toggle: boolean }
  | undefined
let autoscroll = 0
function listPoint(p: Point) {
  const host = list.value!
  const scale = root.value!.getBoundingClientRect()
  const r = host.getBoundingClientRect()
  return {
    x: p.x + ((scale.left - r.left) * props.width) / scale.width,
    y: p.y + ((scale.top - r.top) * props.height) / scale.height,
  }
}
function selectionEnd(cancelled = false) {
  if (cancelled && marquee && box.value) selection.value = marquee.original
  cancelAnimationFrame(autoscroll)
  marquee = undefined
  box.value = undefined
}
function updateBox(p: Point, scroll = true) {
  const host = list.value
  const drag = marquee
  if (!drag || !host) return
  cancelAnimationFrame(autoscroll)
  const point = listPoint(p)
  const dy = point.y > host.clientHeight - 12 ? 1 : point.y < 12 ? -1 : 0
  if (dy && scroll) {
    const before = host.scrollTop
    host.scrollTop += 8 * dy
    if (host.scrollTop !== before) {
      revealScroll()
      autoscroll = requestAnimationFrame(() => updateBox(p))
    }
  }
  const x = host.scrollLeft + limit(point.x, 0, host.clientWidth)
  const y = host.scrollTop + limit(point.y, 0, host.clientHeight)
  const top = Math.min(y, drag.start.y)
  const bottom = Math.max(y, drag.start.y)
  box.value = {
    left: Math.min(x, drag.start.x),
    top,
    width: Math.max(1, Math.abs(x - drag.start.x)),
    height: Math.max(1, bottom - top),
  }
  const names = new Set(drag.add || drag.toggle ? drag.original : [])
  const items = host.querySelectorAll<HTMLElement>('.frow')
  for (const item of items) {
    const rowTop = item.offsetTop
    if (rowTop > bottom) break
    if (rowTop + item.offsetHeight <= top) continue
    const name = item.dataset.row!
    if (drag.toggle && names.has(name)) names.delete(name)
    else names.add(name)
  }
  selection.value = [...names]
}
onUnmounted(() => selectionEnd())
let lastTap = 0,
  lastName = '',
  downEl: HTMLElement | undefined,
  origin: Point,
  initial: Point
function pointer(
  actionType: 'down' | 'move' | 'up',
  p: Point,
  right = false,
  mods: string[] = [],
) {
  const el = target(p),
    n = el?.dataset.row
  hover.value = n || ''
  if (actionType === 'down') {
    downEl = el
    origin = p
    initial = winOffset.value
    if (!right && emptyAt(p, el)) {
      const host = list.value!
      const pt = listPoint(p)
      marquee = {
        start: { x: pt.x + host.scrollLeft, y: pt.y + host.scrollTop },
        original: [...selection.value],
        add: mods.includes('Shift'),
        toggle: mods.includes('Ctrl'),
      }
    }
  }
  if (marquee && actionType !== 'down') {
    if (box.value || Math.hypot(p.x - origin.x, p.y - origin.y) >= 2) {
      lastName = ''
      hover.value = ''
      context.value = undefined
      updateBox(p, actionType === 'move')
      if (actionType === 'up') {
        selectionEnd()
        downEl = undefined
      }
      return
    }
    if (actionType === 'up') {
      // Whitespace on a detail row is still blank. In particular the first
      // tap of a double-tap drag must not select or open the adjacent file.
      if (!marquee.add && !marquee.toggle) selection.value = []
      selectionEnd()
      downEl = undefined
      context.value = undefined
      start.value = false
      lastName = ''
      if (editing.value) commit()
      return
    }
  }
  if (downEl?.dataset.act === 'trackX' || downEl?.dataset.act === 'trackY') {
    scrollThumb(actionType, p, downEl.dataset.act === 'trackX')
    return
  }
  if (actionType === 'down') return
  if (actionType === 'move') {
    if (downEl && downEl.dataset.act === 'title' && !full.value)
      winOffset.value = {
        x: limit(
          initial.x + p.x - origin.x,
          -props.width * 0.63,
          props.width * 0.63,
        ),
        y: limit(
          initial.y + p.y - origin.y,
          -props.height * 0.1,
          props.height * 0.7,
        ),
      }
    if (downEl?.dataset.row && Math.hypot(p.x - origin.x, p.y - origin.y) > 6)
      ghost.value = p
    return
  }
  if (ghost.value) {
    if (el?.dataset.nav) {
      const dest = el.dataset.nav
      files[dest] ??= []
      const name = downEl?.dataset.row
      const f = files[path.value].find((v) => v.name === name)
      if (f && dest !== path.value) {
        files[dest].push(f)
        files[path.value] = files[path.value].filter((v) => v !== f)
        emit('notice', '已移动到 ' + dest)
      }
    }
    ghost.value = undefined
    downEl = undefined
    return
  }
  downEl = undefined
  if (!el?.closest('.context')) context.value = undefined
  if (!el?.closest('.startMenu')) start.value = false
  if (editing.value && !el?.dataset.field) commit()
  if (n) {
    const double = performance.now() - lastTap < 410 && n === lastName
    if (!right || !selection.value.includes(n)) select(n, mods)
    lastTap = performance.now()
    lastName = n
    if (double && !right) {
      action('打开')
      lastName = ''
    }
  } else if (!right) el?.click()
  if (right) {
    if (!n) selection.value = []
    context.value = {
      x: Math.min(p.x, props.width - 178),
      y: Math.min(p.y, props.height - 216),
    }
  }
}
// Dragging the virtual display should never scroll a DOM ancestor. The list
// and navigation pane expose programmatic offsets only, for both axes.
const navigation = ref<HTMLElement>(),
  columns = ref<HTMLElement>()
const trackX = ref<HTMLElement>(),
  trackY = ref<HTMLElement>()
let scrollTimer = 0
function syncScroll() {
  const el = list.value
  if (!el || !el.clientWidth || !columns.value) return
  columns.value.style.transform = 'translateX(' + -el.scrollLeft + 'px)'
  for (const horizontal of [true, false]) {
    const track = horizontal ? trackX.value : trackY.value
    if (!track) continue
    const size = horizontal ? el.clientWidth : el.clientHeight
    const total = horizontal ? el.scrollWidth : el.scrollHeight
    const offset = horizontal ? el.scrollLeft : el.scrollTop
    track.hidden = total <= size
    if (track.hidden) continue
    const thumb = track.firstElementChild as HTMLElement
    const length = Math.max(18, (size * size) / total)
    const position = ((size - length) * offset) / (total - size)
    thumb.style[horizontal ? 'width' : 'height'] = length + 'px'
    thumb.style.transform = horizontal
      ? 'translateX(' + position + 'px)'
      : 'translateY(' + position + 'px)'
  }
}
function revealScroll() {
  const el = list.value?.parentElement
  if (!el) return
  el.classList.add('scrolling')
  clearTimeout(scrollTimer)
  scrollTimer = window.setTimeout(() => el.classList.remove('scrolling'), 550)
}
const scrollObserver = new ResizeObserver(syncScroll)
onMounted(() => {
  scrollObserver.observe(list.value!)
  syncScroll()
})
watch(rows, () => nextTick(syncScroll))
onUnmounted(() => {
  clearTimeout(scrollTimer)
  scrollObserver.disconnect()
})
function areaAt(p: Point): ScrollArea {
  const node = target(p)
  if (node?.closest('.scroll-x')) return 'trackX'
  if (node?.closest('.scroll-y')) return 'trackY'
  if (node?.closest('aside')) return 'navigation'
  if (node?.closest('.pane')) return 'files'
  if (node?.dataset.act === 'title' && !full.value) return 'title'
  return 'surface'
}
function wheel(delta: Point, area: ScrollArea) {
  const el = area === 'navigation' ? navigation.value : list.value
  if (
    !el ||
    !showExplorer.value ||
    popup.value ||
    area === 'surface' ||
    area === 'title'
  )
    return false
  const beforeX = el.scrollLeft,
    beforeY = el.scrollTop
  if (delta.x) el.scrollLeft += delta.x
  if (delta.y) el.scrollTop += delta.y
  if (el === list.value) {
    syncScroll()
    revealScroll()
  }
  return el.scrollLeft !== beforeX || el.scrollTop !== beforeY
}
let trackOrigin: Point | undefined
function scrollThumb(
  action: 'down' | 'move' | 'up',
  p: Point,
  horizontal: boolean,
) {
  const el = list.value
  if (!el) return
  const track = horizontal ? trackX.value : trackY.value
  if (!track) return
  const size = horizontal ? el.clientWidth : el.clientHeight
  const total = horizontal ? el.scrollWidth : el.scrollHeight
  const length = Math.max(18, (size * size) / total)
  if (action === 'down') {
    const r = track.getBoundingClientRect(),
      rootRect = root.value!.getBoundingClientRect()
    const start = horizontal
      ? ((r.left - rootRect.left) * props.width) / rootRect.width
      : ((r.top - rootRect.top) * props.height) / rootRect.height
    const local = (horizontal ? p.x : p.y) - start
    const at =
      ((horizontal ? el.scrollLeft : el.scrollTop) * (size - length)) /
      (total - size)
    if (local < at || local > at + length) {
      const page = local < at ? -size : size
      wheel(horizontal ? { x: page, y: 0 } : { x: 0, y: page }, 'files')
    }
    trackOrigin = { x: el.scrollLeft, y: el.scrollTop }
  } else if (trackOrigin) {
    const ratio = (total - size) / Math.max(1, size - length)
    if (horizontal) el.scrollLeft = trackOrigin.x + (p.x - origin.x) * ratio
    else el.scrollTop = trackOrigin.y + (p.y - origin.y) * ratio
    syncScroll()
    revealScroll()
  }
  if (action === 'up') {
    downEl = undefined
    trackOrigin = undefined
  }
}

function reset() {
  selectionEnd(true)
  downEl = undefined
  ghost.value = undefined
}
function resize() {
  maximize.value = !full.value
  winOffset.value = { x: 0, y: 0 }
}
onMounted(() => {
  root.value
    ?.querySelectorAll('button')
    .forEach((b) => (b.dataset.act = 'click'))
})
defineExpose({ pointer, wheel, key, typeText, reset, areaAt })
function taskSearch() {
  showExplorer.value = true
  edit('search')
}
</script>
<template>
  <div ref="root" class="desktop" :class="{ tiny: width < 850 }">
    <div class="shortcuts">
      <button
        v-for="[s, icon] in [
          ['此电脑', 'pc'],
          ['回收站', 'bin'],
          ['Microsoft Edge', 'microsoft-edge'],
          ['vhd', 'folder'],
        ]"
        :key="s"
        @click="s === 'Microsoft Edge' ? action(s) : go(s)"
      >
        <Glyph :name="icon" :size="39" />{{ s }}
      </button>
    </div>
    <section
      v-show="showExplorer"
      class="explorer"
      :class="{ maxed: full }"
      :style="{
        transform: full
          ? ''
          : 'translate(' + winOffset.x + 'px,' + winOffset.y + 'px)',
      }"
    >
      <div class="titlebar" data-act="title">
        <Glyph name="folder" /><i /><Glyph name="clipboard-task" /><Glyph
          name="folder"
        /><ChevronDown :size="12" /><i />{{ path }}
        <div class="windowControls">
          <button @click="showExplorer = false"><Minus /></button
          ><button @click="resize">
            <component :is="full ? Copy : Square" /></button
          ><button @click="showExplorer = false"><X /></button>
        </div>
      </div>
      <div class="tabsWin">
        <button
          v-for="t in ['文件', '主页', '共享', '查看']"
          :key="t"
          :class="{ chosen: t === ribbon }"
          @click="t === '文件' ? action('文件') : (ribbon = t)"
        >
          {{ t }}</button><button
          style="margin-left: auto; width: 25px"
          @click="compact = !compact"
        >
          <component
            :is="compact ? ChevronDown : ChevronUp"
            :size="14"
          /></button
        ><Glyph name="question-circle" :size="16" />
      </div>
      <div v-show="!compact" class="ribbon">
        <template v-if="ribbon === '主页'">
          <div class="group" title="剪贴板">
            <button @click="action('固定到')">
              <Pin
                color="#779bc0"
                fill="#abc6e2"
                :size="30"
                :stroke-width="1"
              />固定到<br />快速访问</button
            ><button @click="copy">
              <Copy
                :size="29"
                stroke-width="1.2"
                color="#97afc8"
                fill="#e3ecf6"
              />复制</button
            ><button @click="paste">
              <Glyph name="clipboard" :size="33" />粘贴</button
            ><button @click="action('剪切')">
              <Scissors color="#3180a4" :size="17" /><Columns2
                :size="17"
                color="#6298c3"
              /><Glyph name="clipboard-task" />
            </button>
          </div>
          <div class="group" title="组织">
            <div>
              <button @click="action('移动到')">
                <Glyph name="folder" />移动到⌄</button
              ><button @click="action('复制到')">
                <Glyph name="folder" />复制到⌄
              </button>
            </div>
            <div>
              <button @click="action('删除')">
                <X :size="19" color="#c3322b" :stroke-width="4" />删除⌄</button
              ><button @click="action('重命名')">
                <Glyph name="edit" />重命名
              </button>
            </div>
          </div>
          <div class="group" title="新建">
            <button @click="action('新建文件夹')">
              <Glyph name="folder" :size="31" />新建<br />文件夹</button
            ><button @click="action('新建文件夹')">
              <Glyph name="document" /><Copy :size="16" color="#8095a9" />
            </button>
          </div>
          <div class="group" title="打开">
            <button @click="action('属性')">
              <Glyph name="clipboard-task" :size="33" />属性⌄
            </button>
          </div>
          <div class="group" title="选择">
            <div>
              <button
                v-for="(a, i) in ['全部选择', '全部取消', '反向选择']"
                :key="a"
                @click="action(a)"
              >
                <CheckSquare
                  :size="16"
                  :color="i === 1 ? '#b8bec3' : '#4198cc'"
                  :fill="i === 1 ? 'white' : '#c4e3fa'"
                />{{ a }}
              </button>
            </div>
          </div>
        </template>
        <div v-else class="group" :title="ribbon">
          <button
            v-for="a in ribbon === '查看'
              ? ['刷新', '全部选择', '属性']
              : ['复制', '移动到', '复制到']"
            :key="a"
            data-act="click"
            @click="action(a)"
          >
            <Glyph name="folder" :size="26" />{{ a }}
          </button>
        </div>
      </div>
      <div class="address">
        <button @click="historyNav(true)"><ArrowLeft /></button
        ><button @click="historyNav(false)"><ArrowRight /></button
        ><ChevronDown :size="12" /><button @click="action('上一级')">
          <ArrowUp />
        </button>
        <div
          class="addressPath"
          data-act="edit"
          data-field="address"
          @click="edit('address')"
        >
          <Glyph name="folder" /><span
            v-if="editing === 'address'"
            class="caret"
            >{{ editValue }}</span
          ><template v-else
            ><button
              v-for="p in crumb"
              :key="p"
              data-act="link"
              @click.stop="go(p)"
            >
              <ChevronRight :size="12" />{{ p }}
            </button></template
          ><ChevronDown style="margin-left: auto" :size="15" />
        </div>
        <button class="reload" @click="action('刷新')"><RotateCw /></button>
        <button class="searchbox" data-field="search" @click="edit('search')">
          <span :class="{ caret: editing === 'search' }">{{
            query || (!editing && width > 850 ? '搜索 ' + path : '')
          }}</span><Search />
        </button>
      </div>
      <div class="bodyWin">
        <aside ref="navigation" data-act="navigation">
          <button
            v-for="([s, ic], i) in nav"
            :key="s"
            :data-nav="s"
            :class="{
              major: [0, 9, 14].includes(i),
              navSel: s === (path === 'vhd' ? '母鸡系统盘 (C:)' : path),
            }"
            @click="go(s)"
          >
            <Glyph :name="ic" />{{ s
            }}<Pin
              v-if="i > 0 && i < 5"
              :size="11"
              fill="#aaa"
              color="#aaa"
              style="margin-left: auto"
            />
          </button>
        </aside>
        <div class="pane">
          <div class="headClip">
            <div class="columns" ref="columns" data-act="columns">
              <button
                v-for="[k, n] in [
                  ['name', '名称'],
                  ['date', '修改日期'],
                  ['kind', '类型'],
                  ['size', '大小'],
                ]"
                :key="k"
                @click="sort === k ? (dir *= -1) : ((sort = k), (dir = 1))"
              >
                {{ n
                }}<component
                  :is="dir > 0 ? ChevronUp : ChevronDown"
                  v-if="k === (sort || 'name')"
                  :size="12"
                />
              </button>
            </div>
          </div>
          <div
            class="rows"
            @scroll="syncScroll"
            ref="list"
            data-act="area"
            @click="selection = []"
          >
            <div
              v-for="f in rows"
              :key="f.name"
              class="frow"
              :class="{
                sel: selection.includes(f.name),
                over: hover === f.name,
              }"
              data-act="item"
              :data-row="f.name"
            >
              <span
                ><Glyph :name="f.icon" /><span
                  v-if="editing === 'rename' && selected === f"
                  class="caret rename"
                  >{{ editValue }}</span
                ><template v-else>{{ f.name }}</template></span
              ><span>{{ f.date }}</span
              ><span>{{ f.kind }}</span
              ><span>{{ f.size }}</span>
            </div>
            <div
              v-if="box"
              class="marquee"
              aria-hidden="true"
              :style="{
                left: box.left + 'px',
                top: box.top + 'px',
                width: box.width + 'px',
                height: box.height + 'px',
              }"
            />
            <p v-if="!rows.length">
              {{ query ? '没有与搜索条件匹配的项。' : '此文件夹为空。' }}
            </p>
          </div>
          <div ref="trackX" class="scroll-x" data-act="trackX" hidden>
            <i />
          </div>
          <div ref="trackY" class="scroll-y" data-act="trackY" hidden>
            <i />
          </div>
        </div>
      </div>
      <footer>
        {{ rows.length }} 个项目
        <span v-if="selection.length">选中 {{ selection.length }} 个项目</span
        ><AlignJustify
          :size="18"
          color="#247098"
          style="margin-left: auto; background: #d9efff"
        /><Glyph name="image" />
      </footer>
    </section>
    <div class="taskbar">
      <button @click="start = !start"><Glyph name="start" :size="19" /></button
      ><button class="taskSearch" @click="taskSearch">
        <Search :size="19" />在这里输入你要搜索的内容</button
      ><button @click="showExplorer = !showExplorer">
        <Columns2 :size="21" />
      </button>
      <button
        v-for="ic in [
          'microsoft-edge',
          'explorer',
          'mail',
          'terminal',
          'visual-studio-code',
        ]"
        :key="ic"
        :class="{ running: ic === 'explorer' && showExplorer }"
        @click="ic === 'explorer' ? (showExplorer = !showExplorer) : action(ic)"
      >
        <Glyph :name="ic" :size="24" />
      </button>
      <ChevronUp :size="16" style="margin-left: auto" /><Monitor
        :size="16"
      /><Volume2 :size="16" />中<span class="clock"
        >{{ now.toTimeString().slice(0, 5) }}<br />{{
          now.toLocaleDateString('zh-CN')
        }}</span
      ><MessageSquare :size="17" />
    </div>
    <div v-if="start" class="startMenu">
      <button
        v-for="s in ['此电脑', '文档', '图片', '下载', 'vhd']"
        data-act="click"
        :key="s"
        @click="go(s)"
      >
        <Glyph :name="s === '此电脑' ? 'pc' : 'folder'" :size="24" />{{ s }}
      </button>
    </div>
    <div
      v-if="context"
      class="context"
      :style="{ left: context.x + 'px', top: context.y + 'px' }"
    >
      <button v-for="a in menu" data-act="click" :key="a" @click="action(a)">
        {{ a }}
      </button>
    </div>
    <div
      v-if="ghost"
      class="ghost"
      :style="{ left: ghost.x + 'px', top: ghost.y + 'px' }"
    >
      <Glyph name="document" :size="40" />
    </div>
    <div v-if="popup" class="winDialog">
      <strong>{{ popup }}</strong>
      <div>
        <Glyph :name="selected?.icon || 'folder'" :size="32" />{{
          selected?.name || path
        }}　{{ selected?.size }}
      </div>
      <small>{{ selected?.date }}　{{ selected?.kind || '本地模拟会话' }}</small
      ><button data-act="click" @click="popup = ''">确定</button>
    </div>
  </div>
</template>
<style src="./desktop.css"></style>
