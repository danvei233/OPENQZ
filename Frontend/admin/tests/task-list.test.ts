// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import TasksPage from '../src/pages/TasksPage.vue'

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
