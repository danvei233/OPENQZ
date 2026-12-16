import { computed, onMounted, onUnmounted, ref, watch, type Ref } from 'vue'

// Keep a single dock mounted across IME, shortcuts and function keys. Its
// layout always lands at the right edge, only its visual transform animates.
export function terminalDock(
  mode: Ref<'off' | 'kbd' | 'keys'>,
  anchor: Ref<number | null>,
  space: Ref<number>,
  visible: () => boolean,
) {
  const dock = ref<HTMLElement>()
  const resting = ref(window.innerHeight)
  const heldEdge = ref<number | null>(null)
  const edge = computed(() => anchor.value ?? heldEdge.value)
  const bottom = computed(() => {
    if (mode.value === 'off') return 'env(safe-area-inset-bottom, 0px)'
    if (mode.value === 'keys')
      return 'max(0px, calc(100% - var(--rest) + var(--grid) + env(safe-area-inset-bottom, 0px)))'
    return edge.value === null
      ? space.value + 'px'
      : 'max(0px, calc(100% - ' + edge.value + 'px))'
  })
  let y: number | undefined
  let motion: Animation | undefined
  let release = 0
  let width = innerWidth
  const reduced = matchMedia('(prefers-reduced-motion: reduce)')
  function update() {
    const el = dock.value
    if (!el || !visible()) return
    const target = el.offsetTop
    if (target === y) return
    const from =
      motion?.playState === 'running' && y !== undefined
        ? y + el.getBoundingClientRect().top - target
        : y
    motion?.cancel()
    y = target
    if (from === undefined || reduced.matches || !el.animate) return
    // Shrinking layout already clips the bottom of the screen. Keep the
    // toolbar reachable even on hosts reporting only the final IME frame.
    const dy = Math.min(from, innerHeight - el.offsetHeight) - target
    // Native IME resize events already describe an animation. Don't run a
    // competing transition for every candidate row or viewport adjustment.
    if (Math.abs(dy) < 1 || (mode.value === 'kbd' && dy > -60)) return
    motion = el.animate(
      [
        { transform: 'translateY(' + dy + 'px)' },
        { transform: 'translateY(0)' },
      ],
      {
        duration: Math.abs(dy) < 60 ? 60 : dy < 0 ? 145 : 80,
        easing: 'cubic-bezier(.2,.72,.3,1)',
      },
    )
  }
  function resize() {
    if (innerWidth !== width) {
      width = innerWidth
      y = undefined
      resting.value = innerHeight
      heldEdge.value = null
    }
    if (mode.value === 'off') resting.value = innerHeight
    if (innerHeight < resting.value) heldEdge.value = null
    update()
  }
  watch(
    mode,
    (next, old) => {
      clearTimeout(release)
      heldEdge.value = null
      if (old === 'off') resting.value = innerHeight
      if (old === 'keys' && next === 'kbd' && dock.value) {
        // Wait at the panel edge until the OS has supplied its first frame.
        heldEdge.value = dock.value.getBoundingClientRect().bottom
        release = window.setTimeout(() => (heldEdge.value = null), 550)
      }
      if (next === 'off') resting.value = innerHeight
    },
    { flush: 'sync' },
  )
  watch([anchor, space], () => {
    if (anchor.value !== null || space.value > 0) heldEdge.value = null
  })
  watch(
    [bottom, resting, visible],
    () => {
      if (!visible()) {
        motion?.cancel()
        y = undefined
      } else update()
    },
    { flush: 'post' },
  )
  onMounted(() => {
    update()
    window.addEventListener('resize', resize)
  })
  onUnmounted(() => {
    motion?.cancel()
    clearTimeout(release)
    window.removeEventListener('resize', resize)
  })
  return { dock, resting, bottom }
}
