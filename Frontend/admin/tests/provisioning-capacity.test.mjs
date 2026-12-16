import { expect, it } from 'vitest'

import { capacityShare, nodeCapacity } from '../src/lib/provisioningCapacity.mjs'

it('uses configured capacity and the actual matching data volume rather than live load or another disk', () => {
  const node = { options: { host_cpu_cores: 40, host_bandwidth_mbps: 1000, data_path: 'E:\\vms\\data' } }
  const monitor = { cpuUsage: 91, memory: 65536, memoryUnit: 'MB', space: [{ name: 'C:', size: 128 }, { name: 'E:', size: 500 }] }
  expect(nodeCapacity(node, monitor)).toEqual({ cpu: 40, memory: 64, disk: 500, bandwidth: 1000 })
  expect(capacityShare(250, nodeCapacity(node, monitor).disk)).toBe(50)
  expect(capacityShare(640, nodeCapacity(node, monitor).disk)).toBe(128)
})

it('leaves unknown capacities empty and handles nested mount points', () => {
  const monitor = { cpuUsage: 100, memory: 32, memoryUnit: 'GB', space: [{ name: '/', size: 32 }, { name: '/var/lib', size: 2000 }] }
  expect(nodeCapacity({ options: { data_path: '/var/lib/vms', bandwidth_in: 1000 } }, monitor)).toEqual({
    cpu: null,
    memory: 32,
    disk: 2000,
    bandwidth: null,
  })
  expect(capacityShare(0, 32)).toBe(0)
  expect(capacityShare(1, null)).toBeNull()
})
