export const sameOpenQzId = (left, right) => left != null && right != null && left !== '' && right !== ''
  && String(left) === String(right)

export function normalizeOpenQzId(value) {
  if (typeof value === 'number') return Number.isSafeInteger(value) && value > 0 ? value : null
  if (typeof value !== 'string' || value.length > 128 || !/^[\w-]+$/.test(value)) return null
  if (!/^\d+$/.test(value)) return value
  return normalizeOpenQzId(Number(value))
}
