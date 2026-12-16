// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import ManagedHostConsole from '../src/components/ManagedHostConsole.vue'

const vm = { id: 12, name: '实验机', generation: 1, state: 'Off', cpu: 2, cpuUsage: 0, memory: 1024 ** 3, disks: [], nics: [], boot: ['CD', 'IDE', 'LegacyNetworkAdapter', 'Floppy'] }
const task = { id: 51, instanceId: 12, action: 'power', state: 'queued', createdAt: '2026-12-12T00:00:00Z' }

function setup(canWrite = true) {
  const api = {
    hostQuery: vi.fn().mockImplementation(async (_host, operation) => ({
      state: 'succeeded',
      result: operation.action === 'list' ? [vm] : operation.action === 'get' ? vm : { items: [] },
    })),
    hostTasks: vi.fn().mockResolvedValue([]),
    hostTask: vi.fn().mockResolvedValue({ ...task, state: 'succeeded' }),
    submitHostTask: vi.fn().mockResolvedValue(task),
  }
  const wrapper = mount(ManagedHostConsole, {
    props: { api, host: { id: 3, name: 'R620' }, canWrite },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' } } },
  })
  const button = (text: string) => wrapper.findAll('button').find(node => node.text() === text)!
  return { api, wrapper, button }
}

it('keeps the request key when retrying a failed delivery and displays the raw error', async () => {
  const { api, wrapper, button } = setup()
  try {
    await flushPromises()
    api.submitHostTask.mockRejectedValueOnce(new Error('dial tcp 192.168.9.254:443: connection reset'))
    await button('开机').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('dial tcp 192.168.9.254:443: connection reset')
    await button('开机').trigger('click')
    await flushPromises()
    const first = api.submitHostTask.mock.calls[0]
    const second = api.submitHostTask.mock.calls[1]
    expect(first[0]).toBe(3)
    expect(first[1].key).toMatch(/^[\w-]{43}$/)
    expect(second[1]).toEqual(first[1])
    expect(first[1].operation).toEqual({ action: 'power', instanceId: 12, params: { action: 'start' } })
    expect(wrapper.text()).toContain('排队中')
  }
  finally {
    wrapper.unmount()
  }
})

it('keeps edit values after a submission error and sends only changed settings', async () => {
  const { api, wrapper, button } = setup()
  try {
    await flushPromises()
    await button('编辑').trigger('click')
    await flushPromises()
    const inputs = wrapper.findAll('.dialog-form input')
    await inputs[0].setValue('新名称')
    api.submitHostTask.mockRejectedValueOnce(new Error('Hyper-V task store: access denied'))
    await wrapper.get('.dialog-form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('.dialog-form [role="alert"]').text()).toContain('Hyper-V task store: access denied')
    expect(wrapper.get('.dialog-form input').element.value).toBe('新名称')
    await wrapper.get('.dialog-form').trigger('submit')
    await flushPromises()
    expect(api.submitHostTask.mock.calls[1][1].operation).toEqual({ action: 'update', instanceId: 12, params: { name: '新名称' } })
    expect(wrapper.find('.dialog-form').exists()).toBe(false)
  }
  finally {
    wrapper.unmount()
  }
})

it('hides mutation controls from read-only administrators', async () => {
  const { api, wrapper } = setup(false)
  try {
    await flushPromises()
    expect(wrapper.text()).toContain('实验机')
    expect(wrapper.findAll('button').some(node => node.text() === '开机')).toBe(false)
    expect(api.submitHostTask).not.toHaveBeenCalled()
  }
  finally {
    wrapper.unmount()
  }
})

it('reads native boot order and submits the selected priority through a durable task', async () => {
  const { api, wrapper, button } = setup()
  try {
    await flushPromises()
    await button('启动顺序').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('.dialog-form li').map(node => node.text())).toEqual(['光驱', '硬盘', '网络', '软盘'])
    await wrapper.get('.dialog-form select').setValue('disk')
    await wrapper.get('.dialog-form').trigger('submit')
    await flushPromises()
    expect(api.submitHostTask.mock.calls[0][1].operation).toEqual({ action: 'boot', instanceId: 12, params: { devices: ['disk'] } })
    expect(wrapper.find('.dialog-form').exists()).toBe(false)
  }
  finally {
    wrapper.unmount()
  }
})

it('keeps the existing boot order when the administrator submits without changing priority', async () => {
  const { api, wrapper, button } = setup()
  try {
    await flushPromises()
    await button('启动顺序').trigger('click')
    await flushPromises()
    await wrapper.get('.dialog-form').trigger('submit')
    await flushPromises()
    expect(api.submitHostTask).not.toHaveBeenCalled()
    expect(wrapper.find('.dialog-form').exists()).toBe(false)
  }
  finally {
    wrapper.unmount()
  }
})

it('disables boot priority changes for a running virtual machine', async () => {
  const { api, wrapper, button } = setup()
  api.hostQuery.mockImplementation(async (_host, operation) => ({
    state: 'succeeded',
    result: operation.action === 'list' ? [vm] : operation.action === 'get' ? { ...vm, state: 'Running' } : { items: [] },
  }))
  try {
    await flushPromises()
    await button('启动顺序').trigger('click')
    await flushPromises()
    expect(wrapper.get('.dialog-form select').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('关机后可修改')
    await wrapper.get('.dialog-form').trigger('submit')
    await flushPromises()
    expect(api.submitHostTask).not.toHaveBeenCalled()
  }
  finally {
    wrapper.unmount()
  }
})

it('retains older task pages and refreshes a pending task outside the latest page', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  const { api, wrapper, button } = setup()
  const recent = Array.from({ length: 50 }, (_, index) => ({ ...task, id: 100 - index, state: 'succeeded' }))
  api.hostTasks.mockResolvedValue(recent)
  try {
    await flushPromises()
    // The initial refresh starts before the mock changes.
    await button('刷新').trigger('click')
    await flushPromises()
    await button('任务').trigger('mousedown', { button: 0, ctrlKey: false })
    await flushPromises()
    api.hostTasks.mockResolvedValueOnce([{ ...task, id: 1 }])
    await button('加载更早任务').trigger('click')
    await flushPromises()
    expect(api.hostTasks).toHaveBeenLastCalledWith(3, 51)
    expect(wrapper.findAll('tbody tr')).toHaveLength(51)
    api.hostTask.mockResolvedValue({ ...task, id: 1, state: 'failed', error: 'native Hyper-V failure' })
    vi.advanceTimersByTime(5000)
    await flushPromises()
    expect(api.hostTask).toHaveBeenCalledWith(3, 1)
    expect(wrapper.findAll('tbody tr')).toHaveLength(51)
    expect(wrapper.text()).toContain('native Hyper-V failure')
  }
  finally {
    wrapper.unmount()
    vi.useRealTimers()
  }
})
