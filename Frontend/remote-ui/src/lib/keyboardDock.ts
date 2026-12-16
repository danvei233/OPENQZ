// A narrow floating IME may expose a full CSS inset height. Do not treat it
// as a dock even when its lower edge happens to touch the screen.
export function floatingKeyboard(
  width: number,
  height: number,
  keyboard?: { width: number; height: number; top: number },
  cssWidth = 0,
) {
  if (keyboard && keyboard.width > 0 && keyboard.height > 0) {
    return (
      keyboard.width < width * 0.9 ||
      (keyboard.top > 0 && keyboard.top + keyboard.height < height - 80)
    )
  }
  return cssWidth > 0 && cssWidth < width * 0.9
}

// This flag belongs to the document. Set it before focus, keep it stable
// across ABC / function pad swaps, and restore only changes we own.
type VirtualKeyboardPolicy = { overlaysContent?: boolean }
export function createSessionPolicy() {
  let owned: VirtualKeyboardPolicy | undefined
  let failed = false
  let previous = ''
  function release() {
    if (!owned) return
    try {
      owned.overlaysContent = false
    } catch {
      /* document detached */
    }
    owned = undefined
  }
  function set(active: boolean, vk?: VirtualKeyboardPolicy) {
    if (!active) {
      release()
      failed = false
      previous = ''
      return
    }
    if (owned || failed || !vk) return
    try {
      if (vk.overlaysContent !== false) return
      vk.overlaysContent = true
      if (vk.overlaysContent) owned = vk
    } catch {
      failed = true
    }
  }
  function missingBounds(snapshot = '') {
    if (!owned) return
    previous = snapshot
    failed = true
    release()
  }
  return {
    set, missingBounds,
    active: () => !!owned,
    failed: () => failed,
    previous: () => previous,
  }
}
export const sessionPolicy = createSessionPolicy()
