// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import TasksPage from '../src/pages/TasksPage.vue'

it('shows elapsed time for a live provision and replaces it with the final duration', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
  vi.setSystemTime(new Date('2026-12-24T15:49:15Z'))
  const row = { id: 32933, action: 'create', createdAt: '2026-12-24T15:44:15Z' }
  const api = {
    tasks: vi.fn().mockResolvedValueOnce([{ ...row, state: 'pending', message: '正在复制系统盘 40%' }]).mockResolvedValue([{ ...row, state: 'succeeded', updatedAt: '2026-12-24T23:57:22+08:00' }]),
  }
  const view = mount(TasksPage, { props: { api, active: true, permissions: ['tasks.read'] } })
  try {
    await flushPromises()
    expect(view.get('tbody').text()).toContain('已等待 5分00秒')
    expect(view.get('tbody').text()).toContain('正在复制系统盘 40%')
    await vi.advanceTimersByTimeAsync(5000)
    await flushPromises()
    expect(view.get('tbody').text()).toContain('耗时 13分07秒')
    expect(view.get('tbody').text()).not.toContain('正在复制')
    await vi.advanceTimersByTimeAsync(10000)
    expect(api.tasks).toHaveBeenCalledTimes(2)
  }
  finally {
    view.unmount()
    vi.useRealTimers()
  }
})

it('matches task host names across ID formats and never displays the host IDs', async () => {
  const api = {
    instances: vi.fn().mockResolvedValue([{ id: 4242, name: '主机东' }]),
    tasks: vi.fn().mockResolvedValue([
      { id: 71, instanceId: '4242', state: 'succeeded', action: 'create' },
      { id: 72, instanceId: 5656, state: 'succeeded', action: 'delete' },
    ]),
  }
  const view = mount(TasksPage, { props: { api, active: true, permissions: ['tasks.read', 'instances.read'] } })
  try {
    await flushPromises()
    expect(view.get('tbody').text()).toContain('主机东')
    expect(view.get('tbody').text()).not.toMatch(/4242|5656/)
    await view.get('[aria-label="搜索任务主机"]').setValue('主机东')
    expect(view.findAll('tbody tr')).toHaveLength(1)
    await view.findAll('button').find(button => button.text() === '主机东')!.trigger('click')
    expect(view.emitted('openInstance')).toEqual([[4242, '主机东']])
  }
  finally {
    view.unmount()
  }
})

it('shows the recorded result without a manual result editor even for administrators', async () => {
  const row = { id: 73, instanceId: 42, instanceName: '主机西', state: 'unknown', action: 'restart', message: '节点未返回有效应答' }
  const api = { instances: async () => [], tasks: async () => [row] }
  const view = mount(TasksPage, { props: { api, active: true, permissions: ['tasks.read', 'instances.read', 'instances.write'] } })
  try {
    await flushPromises()
    expect(view.get('tbody').text()).toContain('节点未返回有效应答')
    expect(view.get('table').text()).not.toMatch(/核实结果|确认结果/)
    expect(view.get('thead').text()).not.toContain('处理')
  }
  finally {
    view.unmount()
  }
})
