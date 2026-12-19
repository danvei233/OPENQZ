// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import SiteSettingsPage from '../src/pages/SiteSettingsPage.vue'

it('keeps billing credentials out of the public site form and clears the draft after activation', async () => {
  const api = {
    siteSettings: async () => ({ title: 'Example' }),
    saveSiteSettings: vi.fn(),
    lightboatSettings: async () => ({ enabled: false, source: 'none' }),
    saveLightboatSettings: vi.fn(async () => ({ enabled: true, source: 'panel' })),
  }
  const view = mount(SiteSettingsPage, { props: { api, active: true } })
  try {
    await flushPromises()
    expect(view.text()).toContain('小黑财务')
    const key = 'example-key-for-billing-only'
    await view.get('#billing-key').setValue(key)
    await view.get('#site-title').setValue('New')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(JSON.stringify(api.saveSiteSettings.mock.calls)).not.toContain(key)
    expect(api.saveLightboatSettings).not.toHaveBeenCalled()
    await view.get('form[aria-label="财务对接"]').trigger('submit')
    await flushPromises()
    expect(api.saveLightboatSettings).toHaveBeenCalledWith({ enabled: true, key })
    expect(view.text()).toContain('已启用')
    expect((view.get('#billing-key').element as HTMLInputElement).value).toBe('')
  }
  finally {
    view.unmount()
  }
})
