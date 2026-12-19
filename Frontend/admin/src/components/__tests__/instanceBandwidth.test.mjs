// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import InstancePage from '@/pages/InstancePage.vue'

import InstanceEditDialog from '../InstanceEditDialog.vue'

const instance = {
  id: '41',
  name: 'vm-test',
  controllerHostId: 12,
  state: 'running',
  cpu: 2,
  memoryMB: 2048,
  diskGB: 10,
  configuration: { bandwidth: 23, os_size: 40, cpu_limit: 80 },
}

const global = {
  stubs: {
    Dialog: { props: ['open'], template: '<div v-if="open"><slot /></div>' },
    InstanceNetwork: true,
    InstanceNetworkRules: true,
    TaskTable: true,
  },
}

it('removes the limit from a running managed instance without changing other options', async () => {
  const api = {
    instance: async () => instance,
    instanceCredentials: async () => ({}),
    updateInstanceConfig: vi.fn(async () => ({ state: 'succeeded' })),
  }
  const wrapper = mount(InstanceEditDialog, { props: { api, row: instance }, global })
  await flushPromises()
  const field = wrapper.get('input[name="bandwidth"]')
  expect(field.element.value).toBe('23')
  await field.setValue('0')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(api.updateInstanceConfig).toHaveBeenCalledWith('41', {
    cpu: 2,
    memoryMB: 2048,
    diskGB: 10,
    configuration: { bandwidth: 0 },
  })
  expect(wrapper.emitted('saved')).toHaveLength(1)
  wrapper.unmount()
})

it('keeps the detail editor open when the controller fails to confirm the new rate', async () => {
  const api = {
    instance: async () => instance,
    instanceTasks: async () => [],
    updateInstanceConfig: vi.fn(async () => ({ id: '73', state: 'failed', message: '带宽回读不一致' })),
  }
  const props = { api, instanceId: '41', active: true, permissions: ['instances.write'] }
  const wrapper = mount(InstancePage, { props, global })
  await flushPromises()
  await wrapper.findAll('button').find(btn => btn.text().includes('修改配置')).trigger('click')
  await wrapper.get('input[name="bandwidth"]').setValue('45')
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()
  expect(api.updateInstanceConfig).toHaveBeenCalledWith('41', expect.objectContaining({ configuration: { bandwidth: 45 } }))
  expect(wrapper.get('form.dialog-form').text()).toContain('带宽回读不一致')
  wrapper.unmount()
})
