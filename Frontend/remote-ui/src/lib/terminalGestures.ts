import { distance, type Point, limit } from './session.ts'

// Once a second finger has landed, suppress clicks and scroll until both lift.
export function terminalGestures(
  font: () => number,
  change: (size: number) => void,
  scroll: (lines: number) => void,
  tap: () => void,
) {
  const contacts = new Map<number, Point>()
  let origin: Point = { x: 0, y: 0 }
  let multi = false,
    moved = false,
    carry = 0,
    initial = 0,
    startFont = 0
  const span = () => {
    const [a, b] = contacts.values()
    return distance(a, b)
  }
  function begin(id: number, p: Point) {
    contacts.set(id, p)
    if (contacts.size === 1) {
      origin = p
      multi = moved = false
      carry = 0
    } else if (contacts.size === 2) {
      multi = true
      initial = Math.max(12, span())
      startFont = font()
    }
  }
  function move(id: number, p: Point) {
    const prev = contacts.get(id)
    if (!prev) return
    contacts.set(id, p)
    if (multi) {
      if (contacts.size === 2)
        change(limit(Math.round((startFont * span()) / initial), 8, 26))
      return
    }
    if (!moved && distance(p, origin) < 6) return
    carry += (moved ? prev.y : origin.y) - p.y
    moved = true
    const h = font() * 1.25
    const lines = Math.trunc(carry / h)
    if (lines) {
      scroll(lines)
      carry -= lines * h
    }
  }
  function end(id: number, p: Point, cancel = false) {
    if (!contacts.has(id)) return
    if (!cancel) move(id, p)
    contacts.delete(id)
    if (!contacts.size && !multi && !moved && !cancel) tap()
  }
  function reset() {
    contacts.clear()
  }
  return { begin, move, end, reset }
}
