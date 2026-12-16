// A touchscreen on a laptop does not make mouse clicks request a soft keyboard.
export function usesTouchInput() {
  return (
    matchMedia('(pointer: coarse)').matches ||
    (navigator.maxTouchPoints > 0 && !matchMedia('(pointer: fine)').matches)
  )
}
