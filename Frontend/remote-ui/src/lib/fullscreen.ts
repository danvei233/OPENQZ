import { ref } from 'vue'
const root = document.documentElement as HTMLElement & {
  webkitRequestFullscreen?: () => void
}
const page = document as Document & {
  webkitFullscreenElement?: Element
  webkitExitFullscreen?: () => void
}
function current() {
  return !!(page.fullscreenElement || page.webkitFullscreenElement)
}
// A fullscreen app launch has no element to exit via document.exitFullscreen.
export const appFullscreen =
  !current() &&
  typeof window !== 'undefined' &&
  window.top === window &&
  window.matchMedia('(display-mode: fullscreen)').matches
export const restoreOffer = ref(false)
export const fullscreen = ref(current())
export const fullscreenMessage = ref('')
let timer = 0,
  offerTimer = 0,
  attempted = false,
  suspended = false
function clearOffer() {
  clearTimeout(offerTimer)
  restoreOffer.value = false
}
function resumeIfNeeded() {
  if (!suspended || page.hidden) return
  suspended = false
  if (current() || appFullscreen) return
  // A background transition does not confer user activation. Re-arm the
  // next touch, and show the normal transient control for manual recovery.
  attempted = false
  clearOffer()
  restoreOffer.value = true
  offerTimer = window.setTimeout(clearOffer, 5000)
}
function suspend() {
  if (fullscreen.value || current()) suspended = true
}
function visibility() {
  if (page.hidden) suspend()
  sync()
  resumeIfNeeded()
}
function failed() {
  fullscreenMessage.value = '浏览器未允许全屏，请在独立浏览器中打开'
  clearTimeout(timer)
  timer = window.setTimeout(() => (fullscreenMessage.value = ''), 2600)
}
async function enter(manual: boolean) {
  clearOffer()
  attempted = true
  if (appFullscreen || current()) return
  try {
    if (typeof root.requestFullscreen === 'function')
      await root.requestFullscreen({
        navigationUI:
          new URLSearchParams(globalThis.location?.search).get('imeMode') ===
          'system'
            ? 'show'
            : 'hide',
      })
    else if (root.webkitRequestFullscreen) root.webkitRequestFullscreen()
    else if (manual) failed()
    sync()
  } catch {
    if (manual) failed()
  }
}
export async function toggleFullscreen() {
  suspended = false
  clearOffer()
  attempted = true
  if (!current()) return enter(true)
  try {
    const exit = globalThis.window?.oqz?.exitFullscreen
    if (exit) await exit()
    else if (typeof document.exitFullscreen === 'function')
      await document.exitFullscreen()
    else page.webkitExitFullscreen?.()
    sync()
  } catch {
    failed()
  }
}
function sync() {
  if (page.hidden && fullscreen.value) suspended = true
  fullscreen.value = current()
  if (fullscreen.value) clearOffer()
}
export function installFullscreen(active: () => boolean) {
  if (appFullscreen) return () => {}
  attempted = current()
  suspended = false
  const first = (e: PointerEvent) => {
    if (
      attempted ||
      !active() ||
      !e.isTrusted ||
      !(e.pointerType === 'touch' || matchMedia('(pointer: coarse)').matches)
    )
      return
    const target = e.target as Element
    if (
      target?.matches?.('[data-fullscreen-reveal]') ||
      target?.closest(
        '[data-fullscreen],.cancel-connection,[data-ime],.keyboard',
      ) ||
      document.activeElement?.matches('textarea[data-ime]')
    )
      return
    void enter(false)
  }
  document.addEventListener('visibilitychange', visibility)
  globalThis.window?.addEventListener('blur', suspend)
  globalThis.window?.addEventListener('focus', visibility)
  globalThis.window?.addEventListener('pagehide', suspend)
  globalThis.window?.addEventListener('pageshow', visibility)
  document.addEventListener('fullscreenchange', sync)
  document.addEventListener('webkitfullscreenchange', sync)
  document.addEventListener('oq-fullscreen', sync)
  document.addEventListener('pointerup', first, true)
  return () => {
    clearTimeout(timer)
    document.removeEventListener('pointerup', first, true)
    clearOffer()
    document.removeEventListener('visibilitychange', visibility)
    globalThis.window?.removeEventListener('blur', suspend)
    globalThis.window?.removeEventListener('focus', visibility)
    globalThis.window?.removeEventListener('pagehide', suspend)
    globalThis.window?.removeEventListener('pageshow', visibility)
    document.removeEventListener('fullscreenchange', sync)
    document.removeEventListener('webkitfullscreenchange', sync)
    document.removeEventListener('oq-fullscreen', sync)
  }
}
