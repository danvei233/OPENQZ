// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import ExpirySettingsPage from '../src/pages/ExpirySettingsPage.vue'

it('upgrades old settings with deletion off and confirms a two-stage policy before saving', async () => {
  const original = { enabled: true, action: 'disconnect', gracePeriodHours: 72, rules: [] }
  const api = {
    expirySettings: async () => original,
    nodes: async () => [{ id: 41, name: '节点一' }],
    saveExpirySettings: vi.fn(async settings => settings),
  }
  const view = mount(ExpirySettingsPage, {
    props: { api, active: true },
    global: { stubs: { Dialog: { props: ['open'], template: '<div v-if="open"><slot /></div>' } } },
  })
  try {
    await flushPromises()
    expect(view.text()).toContain('到期立即断网 → 保留实例')
    await view.get('input[type=number]').setValue('7')
    await view.findAll('input[type=checkbox]')[1]!.setValue(true)
    expect(view.text()).toContain('到期满 7 天断网 → 到期满 14 天删除')
    await view.get('select[aria-label="选择节点"]').setValue('41')
    await view.findAll('button').find(b => b.text() === '添加规则')!.trigger('click')
    await view.get('form').trigger('submit')
    expect(api.saveExpirySettings).not.toHaveBeenCalled()
    await view.findAll('button').find(b => b.text() === '确认并保存')!.trigger('click')
    expect(api.saveExpirySettings).toHaveBeenCalledWith({
      ...original,
      stopAfterDays: 7,
      deleteAfterDays: 14,
      rules: [{ nodeId: 41, enabled: true, action: 'disconnect', gracePeriodHours: 72, stopAfterDays: 7, deleteAfterDays: 0 }],
    })
  }
  finally {
    view.unmount()
  }
})
