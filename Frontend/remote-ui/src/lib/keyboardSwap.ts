// During 123 <-> ABC the same strip moves between the native IME edge
// and the top of the function pad. Only the IME travels to the screen edge.
export function keyboardSwap(
  start: number,
  end: number,
  screen: number,
  ime: number,
  returning: boolean,
  reduced: boolean,
) {
  let progress = 0
  let lastChange = 0
  let measured = false
  return (elapsed: number, visibleEdge: number) => {
    const open = Math.max(
      0,
      Math.min(1, (screen - visibleEdge) / Math.max(1, screen - ime)),
    )
    const reported = returning ? open : 1 - open
    // Prefer frames from the OS. Some browsers expose only the endpoints.
    if (reported > 0.01 && reported < 0.99 && reported > progress) {
      measured = true
      lastChange = elapsed
      progress = reported
    }
    if (measured && reported >= 0.99) progress = 1
    if (!measured || elapsed - lastChange > 65) {
      const t = Math.min(1, Math.max(0, elapsed / 155))
      progress = Math.max(progress, t * t * (3 - 2 * t))
    }
    if (reduced || elapsed >= 230) progress = 1
    return { y: start + (end - start) * progress, done: progress >= 1 }
  }
}
