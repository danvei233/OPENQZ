// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'

import AdminsPage from '../src/pages/AdminsPage.vue'
import RolesPage from '../src/pages/RolesPage.vue'

const dialog = { props: ['open'], template: '<section v-if="open"><slot /></section>' }
const global = { stubs: { Dialog: dialog } }
const admin = { username: 'operator', displayName: '操作员', disabled: false, super: false, roleIds: ['existing-role'], permissions: ['nodes.read'] }
const superAdmin = { username: 'owner', displayName: '系统管理员', disabled: false, super: true, roleIds: [], permissions: [] }
const actor = (effectivePermissions: string[], username = 'delegate') => ({ ...admin, username, effectivePermissions })
const roles = [
  { id: 'assignable-role', name: '节点查看', description: '', permissions: ['nodes.read'] },
  { id: 'restricted-role', name: '节点写入', description: '', permissions: ['nodes.write'] },
]
const permissions = [
  { key: 'nodes.read', label: '查看节点' },
  { key: 'nodes.write', label: '管理节点' },
]
const button = (wrapper: ReturnType<typeof mount>, label: string) => wrapper.findAll('button').find(item => item.text() === label)
async function openEditor(wrapper: ReturnType<typeof mount>, label: string) {
  const action = button(wrapper, label)
  expect(action).toBeDefined()
  await action!.trigger('click')
  await flushPromises()
}

enableAutoUnmount(afterEach)

it('keeps the administrator list read-only without admins.write', async () => {
  const api = {
    me: vi.fn().mockResolvedValue(actor(['admins.read'])),
    admins: vi.fn().mockResolvedValue([admin]),
    roles: vi.fn().mockResolvedValue(roles),
    permissions: vi.fn().mockResolvedValue(permissions),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()

  expect(wrapper.get('tbody').text()).toContain(admin.username)
  expect(button(wrapper, '添加管理员')).toBeUndefined()
  expect(button(wrapper, '编辑')).toBeUndefined()
  expect(button(wrapper, '移入回收站')).toBeUndefined()
  expect(button(wrapper, '批量删除')).toBeUndefined()
  expect(wrapper.find('table input[type="checkbox"]').exists()).toBe(false)
  expect(api.roles).not.toHaveBeenCalled()
})

it('only batch deletes eligible rows after confirmation and lists each outcome', async () => {
  const delegate = actor(['admins.read', 'admins.write'])
  const denied = { ...admin, username: 'blocked', displayName: '删除失败示例' }
  const remaining = { ...admin, username: 'remaining', displayName: '另一个账号' }
  const api = {
    me: vi.fn().mockResolvedValue(delegate),
    admins: vi.fn()
      .mockResolvedValueOnce([delegate, superAdmin, denied, admin, remaining])
      .mockResolvedValue([delegate, superAdmin, denied]),
    roles: vi.fn().mockResolvedValue(roles),
    permissions: vi.fn().mockResolvedValue(permissions),
    deleteAdmin: vi.fn()
      .mockRejectedValueOnce(new Error('后端拒绝删除'))
      .mockResolvedValue(null),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()

  expect(button(wrapper, '批量删除')?.attributes('disabled')).toBeDefined()
  expect(wrapper.get('[aria-label="选择 delegate"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('[aria-label="选择 owner"]').attributes('disabled')).toBeDefined()
  await wrapper.get('[aria-label="选择当前列表可删除的管理员"]').setValue(true)
  await openEditor(wrapper, '批量删除')
  expect(api.deleteAdmin).not.toHaveBeenCalled()
  const confirmation = wrapper.get('[aria-label="待删除的管理员"]').text()
  expect(confirmation).toContain('blocked')
  expect(confirmation).toContain('operator')
  expect(confirmation).toContain('remaining')
  expect(confirmation).not.toContain('delegate')
  expect(confirmation).not.toContain('owner')
  await openEditor(wrapper, '确认批量移入')

  expect(api.deleteAdmin.mock.calls).toEqual([['blocked'], ['operator'], ['remaining']])
  const outcomes = wrapper.get('[aria-label="批量删除结果"]').findAll('li').map(item => item.text())
  expect(outcomes).toEqual(['blocked · 移入失败：后端拒绝删除', 'operator · 已移入回收站', 'remaining · 已移入回收站'])
  expect(wrapper.get('tbody').text()).not.toContain('operator')
  expect(button(wrapper, '批量删除')?.attributes('disabled')).toBeDefined()
})

it('drops hidden rows from the batch selection when searching as a super administrator', async () => {
  const owner = { ...superAdmin, effectivePermissions: ['admins.read', 'admins.write'] }
  const peer = { ...superAdmin, username: 'backup-owner' }
  const api = {
    me: vi.fn().mockResolvedValue(owner),
    admins: vi.fn().mockResolvedValue([owner, peer, admin]),
    roles: vi.fn().mockResolvedValue(roles),
    permissions: vi.fn().mockResolvedValue(permissions),
    deleteAdmin: vi.fn(),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()

  expect(wrapper.get('[aria-label="选择 owner"]').attributes('disabled')).toBeDefined()
  expect(wrapper.get('[aria-label="选择 backup-owner"]').attributes('disabled')).toBeUndefined()
  await wrapper.get('[aria-label="选择当前列表可删除的管理员"]').setValue(true)
  await wrapper.get('[aria-label="搜索管理员"]').setValue('backup')
  await openEditor(wrapper, '批量删除')
  expect(wrapper.get('[aria-label="待删除的管理员"]').text()).toBe('backup-owner')
  await openEditor(wrapper, '取消')
  expect(api.deleteAdmin).not.toHaveBeenCalled()

  await wrapper.get('[aria-label="搜索管理员"]').setValue('')
  expect((wrapper.get('[aria-label="选择 operator"]').element as HTMLInputElement).checked).toBe(false)
})

it('leaves the role list read-only without roles.write', async () => {
  const api = {
    me: vi.fn().mockResolvedValue(actor(['roles.read'])),
    roles: vi.fn().mockResolvedValue(roles),
    permissions: vi.fn().mockResolvedValue(permissions),
  }
  const wrapper = mount(RolesPage, { props: { api, active: true }, global })
  await flushPromises()

  expect(wrapper.get('tbody').text()).toContain(roles[0]!.name)
  expect(button(wrapper, '添加权限组')).toBeUndefined()
  expect(button(wrapper, '编辑')).toBeUndefined()
  expect(button(wrapper, '移入回收站')).toBeUndefined()
})

it('restores an archived administrator and keeps the normal list search when returning', async () => {
  const restored = { ...admin, username: 'returning-admin' }
  const api = {
    me: vi.fn().mockResolvedValue(actor(['admins.read', 'admins.write', 'nodes.read'])),
    admins: vi.fn().mockResolvedValueOnce([admin]).mockResolvedValue([admin, restored]),
    roles: vi.fn().mockResolvedValue(roles),
    permissions: vi.fn().mockResolvedValue(permissions),
    recycledAdmins: vi.fn().mockResolvedValueOnce([{ ...restored, archivedAt: '2026-12-05T12:00:00Z' }]).mockResolvedValue([]),
    restoreAdmin: vi.fn().mockResolvedValue(null),
    purgeAdmin: vi.fn(),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()
  expect(api.recycledAdmins).not.toHaveBeenCalled()
  await wrapper.get('[aria-label="搜索管理员"]').setValue('returning')
  await openEditor(wrapper, '回收站')
  expect(wrapper.get('[aria-label="管理员回收站"]').text()).toContain(restored.username)

  await openEditor(wrapper, '恢复')
  await openEditor(wrapper, '确认恢复')
  expect(api.restoreAdmin).toHaveBeenCalledWith(restored.username)
  expect(wrapper.get('[aria-label="管理员回收站"]').text()).toContain('回收站为空')
  expect(api.admins).toHaveBeenCalledTimes(2)
  await openEditor(wrapper, '返回列表')
  expect((wrapper.get('[aria-label="搜索管理员"]').element as HTMLInputElement).value).toBe('returning')
  expect(wrapper.get('tbody').text()).toContain(restored.username)
})

it('uses the administrator business ID for edit, deletion and recycle operations', async () => {
  const target = { ...admin, id: 31, roleIds: [41, '42'] }
  const api = {
    me: vi.fn().mockResolvedValue(actor(['admins.read', 'admins.write', 'nodes.read'])),
    admins: vi.fn().mockResolvedValue([target]),
    permissions: vi.fn().mockResolvedValue(permissions),
    updateAdmin: vi.fn().mockResolvedValue(target),
    deleteAdmin: vi.fn().mockResolvedValue(null),
    recycledAdmins: vi.fn().mockResolvedValue([{ ...target, id: '31' }]),
    restoreAdmin: vi.fn().mockResolvedValue(null),
    purgeAdmin: vi.fn().mockResolvedValue(null),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()
  await openEditor(wrapper, '编辑')
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()
  expect(api.updateAdmin).toHaveBeenCalledWith(31, expect.objectContaining({ roleIds: [41, 42] }))

  await openEditor(wrapper, '移入回收站')
  await openEditor(wrapper, '确认移入回收站')
  await wrapper.get('[aria-label="选择 operator"]').setValue(true)
  await openEditor(wrapper, '批量删除')
  await openEditor(wrapper, '确认批量移入')
  expect(api.deleteAdmin.mock.calls).toEqual([[31], [31]])

  await openEditor(wrapper, '回收站')
  await openEditor(wrapper, '恢复')
  await openEditor(wrapper, '确认恢复')
  await openEditor(wrapper, '彻底清除')
  await openEditor(wrapper, '确认彻底清除')
  expect(api.restoreAdmin).toHaveBeenCalledWith(31)
  expect(api.purgeAdmin).toHaveBeenCalledWith(31)
})

it('shows archived roles to read-only admins without showing restore or purge controls', async () => {
  const api = {
    me: vi.fn().mockResolvedValue(actor(['roles.read'])),
    roles: vi.fn().mockResolvedValue([]),
    permissions: vi.fn().mockResolvedValue(permissions),
    recycledRoles: vi.fn().mockResolvedValue(roles),
    restoreRole: vi.fn(),
    purgeRole: vi.fn(),
  }
  const wrapper = mount(RolesPage, { props: { api, active: true }, global })
  await flushPromises()
  await openEditor(wrapper, '回收站')

  expect(wrapper.get('[aria-label="权限组回收站"]').text()).toContain(roles[0]!.name)
  expect(button(wrapper, '恢复')).toBeUndefined()
  expect(button(wrapper, '彻底清除')).toBeUndefined()
  expect(button(wrapper, '批量恢复')).toBeUndefined()
  expect(button(wrapper, '批量彻底清除')).toBeUndefined()
})

it('protects archived administrator grants outside the current scope', async () => {
  const direct = { ...admin, username: 'higher-direct', roleIds: [], permissions: ['nodes.write'] }
  const byRole = { ...admin, username: 'higher-role', roleIds: ['restricted-role'], permissions: [] }
  const api = {
    me: vi.fn().mockResolvedValue(actor(['admins.read', 'admins.write', 'roles.read', 'nodes.read'])),
    admins: vi.fn().mockResolvedValue([]),
    roles: vi.fn().mockResolvedValue(roles),
    permissions: vi.fn().mockResolvedValue(permissions),
    recycledAdmins: vi.fn().mockResolvedValue([admin, superAdmin, direct, byRole]),
    restoreAdmin: vi.fn(),
    purgeAdmin: vi.fn(),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()
  await openEditor(wrapper, '回收站')
  const bin = wrapper.get('[aria-label="管理员回收站"]')

  for (const username of ['owner', 'higher-direct', 'higher-role'])
    expect(bin.get(`[aria-label="选择 ${username}"]`).attributes('disabled')).toBeDefined()
  expect(bin.get('[aria-label="选择 operator"]').attributes('disabled')).toBeUndefined()
})

it('purges selected roles only after explicit confirmation and reports mixed outcomes', async () => {
  const [first, second] = roles
  const api = {
    me: vi.fn().mockResolvedValue(actor(['roles.read', 'roles.write', 'nodes.read', 'nodes.write'])),
    roles: vi.fn().mockResolvedValue([]),
    permissions: vi.fn().mockResolvedValue(permissions),
    recycledRoles: vi.fn().mockResolvedValueOnce(roles).mockResolvedValue([second]),
    restoreRole: vi.fn(),
    purgeRole: vi.fn().mockResolvedValueOnce(null).mockRejectedValueOnce(new Error('清除失败示例')),
  }
  const wrapper = mount(RolesPage, { props: { api, active: true }, global })
  await flushPromises()
  await openEditor(wrapper, '回收站')
  await wrapper.get('[aria-label="选择当前回收站列表"]').setValue(true)
  await openEditor(wrapper, '批量彻底清除')
  expect(api.purgeRole).not.toHaveBeenCalled()
  expect(wrapper.get('[aria-label="待处理条目"]').text()).toContain(first!.name)
  await openEditor(wrapper, '取消')
  expect(api.purgeRole).not.toHaveBeenCalled()

  await openEditor(wrapper, '批量彻底清除')
  await openEditor(wrapper, '确认彻底清除')
  expect(api.purgeRole.mock.calls).toEqual([[first!.id], [second!.id]])
  expect(wrapper.get('[aria-label="回收站操作结果"]').text()).toContain('已彻底清除')
  expect(wrapper.get('[aria-label="回收站操作结果"]').text()).toContain('清除失败示例')
  expect(wrapper.get('[aria-label="权限组回收站"] tbody').text()).not.toContain(first!.name)
})

it('updates an administrator while preserving assignments when roles.read is absent', async () => {
  const api = {
    me: vi.fn().mockResolvedValue(actor(['admins.read', 'admins.write', 'nodes.read'])),
    admins: vi.fn().mockResolvedValue([admin]),
    roles: vi.fn().mockRejectedValue(new Error('权限组查询被拒绝')),
    permissions: vi.fn().mockResolvedValue(permissions),
    updateAdmin: vi.fn().mockResolvedValue(admin),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()
  await openEditor(wrapper, '编辑')

  expect(api.roles).not.toHaveBeenCalled()
  expect(wrapper.get('form.dialog-form').find('input[value="existing-role"]').exists()).toBe(false)
  expect(wrapper.get('form.dialog-form').text()).not.toContain('管理节点')
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  await wrapper.get('input[maxlength="120"]').setValue('新显示名称')
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()

  expect(api.updateAdmin).toHaveBeenCalledWith('operator', {
    username: 'operator',
    displayName: '新显示名称',
    disabled: false,
    super: false,
    roleIds: ['existing-role'],
    permissions: ['nodes.read'],
  })
})

it('creates an administrator with no role assignment when roles.read is absent', async () => {
  const api = {
    me: vi.fn().mockResolvedValue(actor(['admins.read', 'admins.write'])),
    admins: vi.fn().mockResolvedValue([]),
    roles: vi.fn().mockRejectedValue(new Error('权限组查询被拒绝')),
    permissions: vi.fn().mockResolvedValue(permissions),
    createAdmin: vi.fn().mockResolvedValue(admin),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()
  await openEditor(wrapper, '添加管理员')

  expect(wrapper.get('form.dialog-form').text()).not.toContain('超级管理员')
  expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  await wrapper.get('input[autocomplete="off"]').setValue('new-admin')
  await wrapper.get('input[maxlength="120"]').setValue('新管理员')
  await wrapper.get('input[type="password"]').setValue('sample-password')
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()

  expect(api.createAdmin).toHaveBeenCalledWith({
    username: 'new-admin',
    displayName: '新管理员',
    password: 'sample-password',
    disabled: false,
    super: false,
    roleIds: [],
    permissions: [],
  })
  expect(api.roles).not.toHaveBeenCalled()
})

it('preserves an assigned ID missing from the catalog when another role is selected', async () => {
  const api = {
    me: vi.fn().mockResolvedValue(actor(['admins.read', 'admins.write', 'roles.read', 'nodes.read'])),
    admins: vi.fn().mockResolvedValue([admin, superAdmin]),
    roles: vi.fn().mockResolvedValue(roles),
    permissions: vi.fn().mockResolvedValue(permissions),
    updateAdmin: vi.fn().mockResolvedValue(admin),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()

  const rootRow = wrapper.findAll('tbody tr').find(row => row.text().includes(superAdmin.username))
  expect(rootRow?.findAll('button')).toHaveLength(0)
  await openEditor(wrapper, '编辑')
  expect(wrapper.find('input[value="restricted-role"]').exists()).toBe(false)
  await wrapper.get('input[value="assignable-role"]').setValue(true)
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()

  expect(api.updateAdmin).toHaveBeenCalledWith('operator', expect.objectContaining({
    roleIds: ['existing-role', 'assignable-role'],
  }))
})

it('toggles only visible direct grants in a business group and preserves existing hidden grants', async () => {
  const target = { ...admin, permissions: ['nodes.read', 'nodes.write', 'tasks.read'] }
  const api = {
    me: vi.fn().mockResolvedValue(actor(['admins.read', 'admins.write', 'nodes.read', 'nodes.write', 'tasks.read'])),
    admins: vi.fn().mockResolvedValue([target]),
    permissions: vi.fn().mockResolvedValue(permissions),
    updateAdmin: vi.fn().mockResolvedValue(target),
  }
  const wrapper = mount(AdminsPage, { props: { api, active: true }, global })
  await flushPromises()
  await openEditor(wrapper, '编辑')

  const group = wrapper.get('[role="checkbox"][aria-label="选择节点管理全部权限"]')
  const disclosure = wrapper.get('button[aria-label="折叠节点管理权限"]')
  await disclosure.trigger('click')
  expect(wrapper.find('[role="checkbox"][aria-label="查看节点"]').exists()).toBe(false)
  await wrapper.get('button[aria-label="展开节点管理权限"]').trigger('click')
  expect(wrapper.get('[role="checkbox"][aria-label="查看节点"]').attributes('aria-checked')).toBe('true')
  await group.trigger('click')
  expect(group.attributes('aria-checked')).toBe('false')
  await wrapper.get('[role="checkbox"][aria-label="管理节点"]').trigger('click')
  expect(group.attributes('aria-checked')).toBe('mixed')
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()

  expect(api.updateAdmin).toHaveBeenCalledWith('operator', expect.objectContaining({
    permissions: ['tasks.read', 'nodes.write'],
  }))
})

it('limits role writes to roles and permission keys within the current grant scope', async () => {
  const api = {
    me: vi.fn().mockResolvedValue(actor(['roles.read', 'roles.write', 'nodes.read'])),
    roles: vi.fn().mockResolvedValue(roles),
    permissions: vi.fn().mockResolvedValue(permissions),
    createRole: vi.fn().mockResolvedValue(roles[0]),
  }
  const wrapper = mount(RolesPage, { props: { api, active: true }, global })
  await flushPromises()

  const [assignable, restricted] = wrapper.findAll('tbody tr')
  expect(assignable?.findAll('button').map(item => item.text())).toEqual(['编辑', '分配权限', '移入回收站'])
  expect(restricted?.findAll('button')).toHaveLength(0)
  await openEditor(wrapper, '添加权限组')
  expect(wrapper.find('[role="checkbox"][aria-label="查看节点"]').exists()).toBe(true)
  expect(wrapper.find('[role="checkbox"][aria-label="管理节点"]').exists()).toBe(false)
  await wrapper.get('[role="checkbox"][aria-label="选择节点管理全部权限"]').trigger('click')
  await wrapper.get('input[maxlength="80"]').setValue('值班员')
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()

  expect(api.createRole).toHaveBeenCalledWith({ name: '值班员', description: '', permissions: ['nodes.read'] })
})
