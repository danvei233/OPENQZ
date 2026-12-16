// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'

import WorkTabs from '../src/components/WorkTabs.vue'

it('tab controls activate and close the selected page', async () => {
  const wrapper = mount(WorkTabs, {
    props: {
      activeKey: 'instances',
      tabs: [
        { key: 'instances', title: '实例管理' },
        { key: 'nodes', title: '节点管理' },
        { key: 'customers', title: '客户管理' },
      ],
    },
  })
  await wrapper.findAll('[role="tab"]')[1].trigger('mousedown', { button: 0, ctrlKey: false })
  expect(wrapper.emitted('activate')?.[0]).toEqual(['nodes'])
  await wrapper.get('[aria-label="关闭 客户管理"]').trigger('click')
  expect(wrapper.emitted('close')?.[0]).toEqual(['customers'])
  expect(wrapper.find('[aria-label="关闭 实例管理"]').exists()).toBe(false)
})

it('emits workspace commands from the tab toolbar', async () => {
  const wrapper = mount(WorkTabs, {
    props: {
      activeKey: 'nodes',
      tabs: ['overview', 'nodes', 'admins'].map(key => ({ key, title: key })),
    },
  })
  for (const [label, event] of [
    ['刷新当前标签页', 'refresh'],
    ['关闭其他标签页', 'closeOthers'],
    ['关闭全部标签页', 'closeAll'],
  ]) {
    await wrapper.get(`[aria-label="${label}"]`).trigger('click')
    expect(wrapper.emitted(event)).toHaveLength(1)
  }
})

it('reorders and closes focused tabs with the keyboard without selecting the target', async () => {
  const wrapper = mount(WorkTabs, {
    props: {
      activeKey: 'nodes',
      tabs: ['overview', 'nodes', 'admins'].map(key => ({ key, title: key })),
    },
  })
  const [, nodes, admins] = wrapper.findAll('[role="tab"]')
  await nodes.trigger('keydown', { key: 'ArrowLeft', altKey: true, shiftKey: true })
  expect(wrapper.emitted('reorder')).toBeUndefined()
  await nodes.trigger('keydown', { key: 'ArrowRight', altKey: true, shiftKey: true })
  expect(wrapper.emitted('reorder')).toEqual([['nodes', 'admins']])
  expect(wrapper.emitted('activate')).toBeUndefined()
  await admins.trigger('keydown', { key: 'Delete' })
  expect(wrapper.emitted('close')).toEqual([['admins']])
  wrapper.unmount()
})
