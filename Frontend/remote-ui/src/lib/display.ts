import { screenSize, limit } from './session.ts'
export type Display = ReturnType<typeof screenSize>
export function displayFor(
  width: number,
  height: number,
  resolution: string,
  scale: number,
  dynamic: boolean,
  ratio: number,
) {
  if (!dynamic && resolution !== 'auto') return screenSize(width, height, resolution, scale)
  const px = (n: number) => limit(Math.round(n * ratio / 2) * 2, 320, 8192)
  return screenSize(width, height, px(width) + 'x' + px(height), scale)
}
export function rotateDisplay(previous: Display) {
  return {
    width: previous.height,
    height: previous.width,
    logicalW: previous.logicalH,
    logicalH: previous.logicalW,
  }
}
export function displayOnResize(
  previous: Display,
  width: number,
  height: number,
  dynamic: boolean,
  scale: number,
  ratio: number,
  rotated: boolean,
  typing: boolean,
  enteringAutoFullscreen = false,
) {
  if (typing || !width || !height) return previous
  if (rotated) return rotateDisplay(previous)
  if (!dynamic && !enteringAutoFullscreen)
    return previous
  const next = displayFor(width, height, 'auto', scale, dynamic, ratio)
  return next.width === previous.width && next.height === previous.height
    ? previous
    : next
}
