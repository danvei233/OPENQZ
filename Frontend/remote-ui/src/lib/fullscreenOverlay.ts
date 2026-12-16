import { ref } from 'vue'

// A hidden button has no hit area. Observe the session's existing pointer
// events to reveal it without ever placing a transparent layer over the desktop.
export function fullscreenOverlay() {
  const shown = ref(false)
  let timer: ReturnType<typeof setTimeout> | undefined
  let inside = false
  function hide() {
    clearTimeout(timer)
    shown.value = false
  }
  function reveal(ms = 5000) {
    clearTimeout(timer)
    shown.value = true
    timer = setTimeout(hide, ms)
  }
  function leave() {
    inside = false
  }
  function hover(type: string, buttons: number, right: number, bottom: number) {
    if (type !== 'mouse' || buttons) return
    const near = right >= 0 && right <= 92 && bottom >= 0 && bottom <= 108
    if (near && !inside) reveal()
    inside = near
  }
  function reset() {
    leave()
    hide()
  }
  return { shown, reveal, reset, hover, leave }
}
