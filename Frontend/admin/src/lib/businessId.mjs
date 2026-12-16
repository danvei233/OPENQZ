export function businessId(value) {
  if (typeof value === 'number')
    return Number.isSafeInteger(value) && value > 0 ? value : ''
  if (typeof value !== 'string' || !/^[\w-]{1,128}$/.test(value))
    return ''
  if (/^\d+$/.test(value)) {
    const id = Number(value)
    return Number.isSafeInteger(id) && id > 0 ? id : ''
  }
  // Keep existing saved workspace links and fixtures usable during deployment.
  return /[a-z_]/i.test(value) ? value : ''
}
