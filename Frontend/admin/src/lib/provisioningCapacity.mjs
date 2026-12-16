function positive(value) {
  const number = Number(value)
  return Number.isFinite(number) && number > 0 ? number : null
}

function dataVolume(space, directory) {
  const volumes = Array.isArray(space) ? space.filter(volume => positive(volume?.size)) : []
  if (volumes.length === 1)
    return positive(volumes[0].size)
  const normalize = value => String(value || '').replaceAll('\\', '/').replace(/\/+$/, '').toLowerCase()
  const path = normalize(directory)
  if (!path)
    return null
  const mounts = volumes.map(volume => ({ name: normalize(volume.name), size: positive(volume.size), root: volume.name === '/' }))
    .filter(volume => (volume.root && path.startsWith('/')) || (volume.name && (path === volume.name || path.startsWith(`${volume.name}/`))))
    .sort((a, b) => b.name.length - a.name.length)
  return mounts[0]?.size ?? null
}

export function nodeCapacity(node, monitor) {
  const options = node?.options ?? {}
  const memory = positive(monitor?.memory)
  const unit = String(monitor?.memoryUnit || '').toUpperCase()
  return {
    cpu: positive(options.host_cpu_cores) ?? positive(monitor?.cpuCores),
    memory: positive(options.host_memory_gb) ?? (memory && (unit === 'MB' ? memory / 1024 : unit === 'GB' ? memory : null)),
    disk: positive(options.host_disk_gb) ?? dataVolume(monitor?.space, options.data_path),
    bandwidth: positive(options.host_bandwidth_mbps) ?? positive(monitor?.bandwidthMbps),
  }
}

export function capacityShare(value, capacity) {
  return capacity && value !== '' && value != null && Number.isFinite(+value) && +value >= 0
    ? Number((100 * Number(value) / capacity).toFixed(1))
    : null
}
