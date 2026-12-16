// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import CustomersPage from '../src/pages/CustomersPage.vue'
import TasksPage from '../src/pages/TasksPage.vue'

const dialog = { props: ['open'], template: '<section v-if="open"><slot /></section>' }

it('requires explicit confirmation before deleting a customer', async () => {
  const api = {
    customers: vi.fn().mockResolvedValue([{ id: 'customer-one', username: 'one', displayName: '一号' }]),
    deleteCustomer: vi.fn().mockResolvedValue({}),
  }
  const view = mount(CustomersPage, { props: { api, active: true, permissions: ['customers.read', 'customers.write'] }, global: { stubs: { Dialog: dialog } } })
  await flushPromises()
  await view.findAll('button').find(button => button.text() === '删除')!.trigger('click')
  expect(api.deleteCustomer).not.toHaveBeenCalled()
  await view.findAll('button').find(button => button.text() === '确认删除')!.trigger('click')
  await flushPromises()
  expect(api.deleteCustomer).toHaveBeenCalledWith('customer-one')
  view.unmount()
})

it('filters tasks by host and submitted date, then resets both filters', async () => {
  const api = {
    instances: vi.fn().mockResolvedValue([{ id: 'one', name: '测试主机' }, { id: 'two', name: '备用主机' }]),
    tasks: vi.fn().mockResolvedValue([
      { id: 'task-today', instanceId: 'one', action: 'stop', state: 'succeeded', createdAt: '2026-07-11T12:00:00' },
      { id: 'task-earlier', instanceId: 'one', action: 'restart', state: 'succeeded', createdAt: '2026-07-09T12:00:00' },
      { id: 'task-other', instanceId: 'two', action: 'start', state: 'succeeded', createdAt: '2026-07-11T12:00:00' },
    ]),
  }
  const view = mount(TasksPage, { props: { api, active: true, permissions: ['tasks.read', 'instances.read'] }, global: { stubs: { Dialog: dialog } } })
  await flushPromises()
  await view.get('[aria-label="搜索任务主机"]').setValue('测试主机')
  await view.get('[aria-label="任务起始日期"]').setValue('2026-07-11')
  await view.get('[role="search"]').trigger('submit')
  expect(view.findAll('tbody tr').map(row => row.find('td').text())).toEqual(['task-today'])
  await view.findAll('button').find(button => button.text() === '重置')!.trigger('click')
  expect(view.findAll('tbody tr')).toHaveLength(3)
  view.unmount()
})

it('shows task records for a tasks-only reader without querying or linking to restricted instances', async () => {
  const api = {
    instances: vi.fn().mockRejectedValue(new Error('拒绝访问')),
    tasks: vi.fn().mockResolvedValue([{ id: 'task-read', instanceId: 'instance-id', action: 'create', state: 'unknown' }]),
  }
  const view = mount(TasksPage, { props: { api, active: true, permissions: ['tasks.read'] } })
  await flushPromises()
  expect(view.get('tbody').text()).toContain('task-read')
  expect(view.get('tbody').text()).not.toContain('instance-id')
  expect(view.get('tbody').find('button').exists()).toBe(false)
  expect(api.instances).not.toHaveBeenCalled()
  view.unmount()
})
