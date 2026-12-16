// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import PermissionCatalogPage from '../src/pages/PermissionCatalogPage.vue'

it('groups only server permissions and expands and collapses the directory', async () => {
  const permissions = vi.fn(async () => [
    { key: 'nodes.read', label: '查看节点' },
    { key: 'nodes.write', label: '管理节点' },
    { key: 'tasks.read', label: '查看任务' },
  ])
  const view = mount(PermissionCatalogPage, { props: { api: { permissions }, active: true } })
  await flushPromises()
  expect(permissions).toHaveBeenCalledTimes(1)

  await view.get('[aria-label="展开全部"]').trigger('click')
  expect(view.findAll('[aria-expanded="true"]')).toHaveLength(2)
  expect(view.text()).toContain('nodes.write')
  expect(view.text()).toContain('重下发网络规则')
  expect(view.text()).toContain('tasks.read')
  expect(view.text()).not.toContain('tasks.write')
  expect(view.text()).not.toContain('admins.read')

  await view.get('[aria-label="折叠全部"]').trigger('click')
  expect(view.findAll('[aria-expanded="true"]')).toHaveLength(0)
  view.unmount()
})

it('finds permissions by key or action description and shows an empty result', async () => {
  const view = mount(PermissionCatalogPage, {
    props: {
      active: true,
      api: {
        permissions: async () => [
          { key: 'roles.write', label: '管理权限组' },
          { key: 'roles.read', label: '查看权限组' },
          { key: 'future.read', label: '查看未来功能' },
        ],
      },
    },
  })
  await flushPromises()
  const search = view.get('[aria-label="搜索权限"]')

  await search.setValue('分配权限')
  expect(view.text()).toContain('roles.write')
  expect(view.text()).not.toContain('roles.read')

  await search.setValue('future.read')
  expect(view.text()).toContain('查看未来功能')

  await search.setValue('没有这个键')
  expect(view.text()).toContain('未找到匹配的权限')
  view.unmount()
})
