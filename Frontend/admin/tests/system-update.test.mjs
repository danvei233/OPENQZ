// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import { effectScope, ref } from 'vue'

import { systemUpdateKey, useSystemUpdate } from '@/composables/useSystemUpdate.js'
import { createAdminApi } from '@/lib/api.js'
import SystemUpdatePage from '@/pages/SystemUpdatePage.vue'

const status = {
  current: 'v1.0.0',
  settings: { source: 'auto', channel: 'release', auto_check: true },
  latest: { tag: 'v1.0.1', notes: '## Notes\n\n- **Safe** [link](https://example.com) [bad](javascript:alert) ![1](https://example.com/tracking)\n\n<script>bad()</script>' },
  available: true,
  rollback: 'v0.9.0',
  totp_enabled: true,
}
let view
let scope

async function workspace(responses) {
  const fetcher = vi.fn(async () => {
    const next = responses.shift()
    if (next instanceof Error)
      throw next
    return Response.json(next, { status: next?.error ? 400 : 200 })
  })
  const api = createAdminApi({ fetcher })
  const reload = vi.fn()
  const permissions = ref(['settings.read', 'settings.write'])
  scope = effectScope()
  const updates = scope.run(() => useSystemUpdate(api, permissions, reload))
  view = mount(SystemUpdatePage, {
    props: { api, active: true },
    global: {
      provide: { [systemUpdateKey]: updates },
      stubs: { Dialog: { template: '<div><slot /></div>' } },
    },
  })
  await flushPromises()
  const button = label => view.findAll('button').find(item => item.text().includes(label))
  return { button, fetcher, reload, permissions, updates }
}

async function submit(value) {
  await view.get('input').setValue(value)
  await view.get('form').trigger('submit')
  await flushPromises()
}

afterEach(() => {
  view?.unmount()
  scope?.stop()
  vi.useRealTimers()
})

it('renders Markdown without executable HTML, unsafe URLs, or embedded images', async () => {
  await workspace([status])
  expect(view.get('article h4').text()).toBe('Notes')
  expect(view.get('article li strong').text()).toBe('Safe')
  expect(view.findAll('article a').map(link => link.attributes('href'))).toEqual(['https://example.com'])
  expect(view.find('article script, article img').exists()).toBe(false)
})

it('requires enrollment before installing and clears the secret when the dialog closes', async () => {
  const unbound = { ...status, totp_enabled: false }
  const { button, fetcher } = await workspace([unbound, { secret: 'EXAMPLE' }, { secret: 'SAMPLE' }, status])
  expect(button('一键更新').element.disabled).toBe(true)
  await button('绑定身份验证器').trigger('click')
  await submit('test-password')
  expect(view.text()).toContain('EXAMPLE')
  await button('取消').trigger('click')
  expect(view.text()).not.toContain('EXAMPLE')
  await button('更新设置').trigger('click')
  await view.get('[name="channel"]').setValue('beta')
  await view.get('[name="source"]').setValue('cnb')
  await view.get('#automatic-check').trigger('click')
  await submit('test-password')
  expect(view.text()).toContain('SAMPLE')
  await submit('12345')
  expect(fetcher).toHaveBeenCalledTimes(3)
  await submit('012345')
  expect(fetcher.mock.calls[3][0]).toBe('/api/v1/admin/system-update/settings')
  expect(JSON.parse(fetcher.mock.calls[3][1].body)).toEqual({ channel: 'beta', source: 'cnb', auto_check: false, code: '012345' })
  expect(view.text()).not.toContain('SAMPLE')
  expect(button('一键更新').element.disabled).toBe(false)
})

it('refreshes cached status while the startup check is in flight without starting another check', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const { fetcher, updates } = await workspace([{ ...status, checking: true, available: false }, status])
  await vi.advanceTimersByTimeAsync(3000)
  await flushPromises()
  expect(updates.status.value.available).toBe(true)
  expect(fetcher.mock.calls.map(([path]) => path)).toEqual(['/api/v1/admin/system-update', '/api/v1/admin/system-update'])
})

it('updates progress across downtime without replaying installation or reloading an old success', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const task = { action: 'install', version: status.latest.tag }
  const done = { ...status, task: { ...task, phase: 'success', progress: 100 } }
  const { button, fetcher, reload } = await workspace([
    done,
    { ...status, task: { ...task, phase: 'restarting', progress: 88 } },
    new Error('offline'),
    { ...done, current: task.version, available: false },
  ])
  expect(reload).not.toHaveBeenCalled()
  await button('一键更新').trigger('click')
  await submit('123456')
  expect(fetcher.mock.calls[1][0]).toBe('/api/v1/admin/system-update/install')
  expect(JSON.parse(fetcher.mock.calls[1][1].body)).toEqual({ version: task.version, code: '123456' })
  expect(view.text()).toContain('88%')
  await vi.advanceTimersByTimeAsync(2000)
  expect(view.text()).toContain('正在重试')
  expect(view.text()).toContain('88%')
  expect(button('检查更新').element.disabled).toBe(true)
  await vi.advanceTimersByTimeAsync(3000)
  expect(reload).toHaveBeenCalledTimes(1)
  expect(fetcher.mock.calls.map(([, init]) => init.method)).toEqual(['GET', 'POST', 'GET', 'GET'])
})

it('requires explicit rollback confirmation and reports a rejected code without closing the dialog', async () => {
  const { button, fetcher } = await workspace([status, { error: '验证码错误' }])
  await button('回滚至').trigger('click')
  expect(fetcher).toHaveBeenCalledTimes(1)
  await submit('123456')
  expect(fetcher.mock.calls[1][0]).toBe('/api/v1/admin/system-update/rollback')
  expect(JSON.parse(fetcher.mock.calls[1][1].body)).toEqual({ version: status.rollback, code: '123456' })
  expect(view.get('form').text()).toContain('验证码错误')
  expect(view.get('input').element.value).toBe('')
})

it('shows a failed manual check and drops the cached snapshot on logout', async () => {
  const { button, fetcher, updates, permissions } = await workspace([status, { error: '更新源不可用' }])
  await button('检查更新').trigger('click')
  await flushPromises()
  expect(fetcher.mock.calls[1][0]).toBe('/api/v1/admin/system-update/check')
  expect(view.get('[role="alert"]').text()).toContain('更新源不可用')
  permissions.value = null
  await flushPromises()
  expect(updates.status.value).toBeNull()
})
