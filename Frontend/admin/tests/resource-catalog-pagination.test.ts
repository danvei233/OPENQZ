// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import ResourceCatalogPage from '../src/pages/ResourceCatalogPage.vue'

const addresses = Array.from({ length: 24 }, (_, index) => ({
  id: `ip-${index + 1}`,
  ip: `192.0.2.${index + 1}`,
  netmask: '255.255.255.0',
  instanceName: index === 23 ? '目标实例' : '',
  instanceId: index === 23 ? 'vm-id' : '',
}))
const dialog = { props: ['open'], template: '<section v-if="open"><slot /></section>' }

it('saves billing placement policies and shows a per-node image diagnostic', async () => {
  const api = {
    listResources: vi.fn(async (kind: string) => kind === 'lines' ? [{ id: '5', name: '线路 A', areaId: '3', areaName: '迁移时的旧名' }] : [{ id: '3', name: '地区 A' }]),
    updateResource: vi.fn(),
    lineImages: vi.fn(async () => ({ managed: true, nodes: [{ name: 'Host A', nodeId: '6', images: [{ file: 'os-guest.vhdx', systemId: 'debian12', id: 77 }] }], images: [{ id: 77 }] })),
  }
  const view = mount(ResourceCatalogPage, {
    props: { api, active: true, kind: 'lines', permissions: ['resources.write', 'nodes.read'] },
    global: { stubs: { Dialog: dialog } },
  })
  try {
    await flushPromises()
    expect(view.get('tbody').text()).toContain('地区 A')
    expect(view.get('tbody').text()).not.toContain('迁移时的旧名')
    await view.get('input[aria-label="搜索线路"]').setValue('地区 A')
    expect(view.get('tbody').text()).toContain('线路 A')
    await view.findAll('button').find(b => b.text() === '节点镜像')!.trigger('click')
    await flushPromises()
    expect(view.text()).toContain('debian12')
    expect(view.text()).toContain('Host A')
    await view.findAll('button').find(b => b.text() === '编辑')!.trigger('click')
    await view.get('[aria-label="调度策略"]').setValue('count')
    await view.get('[aria-label="控制器选择"]').setValue('managed')
    await view.get('[aria-label="镜像策略"]').setValue('intersection')
    await view.get('form.dialog-form').trigger('submit')
    await flushPromises()
    expect(api.updateResource).toHaveBeenCalledWith('lines', '5', expect.objectContaining({ schedulePolicy: 'count', controllerPolicy: 'managed', imagePolicy: 'intersection' }))
  }
  finally {
    view.unmount()
  }
})

function open(kind = 'nat-ips', canWrite = false) {
  const data = { rows: addresses }
  const api = {
    listResources: vi.fn(async (resource: string) => resource === 'ip-pools' ? [] : data.rows),
  }
  const view = mount(ResourceCatalogPage, {
    props: { api, active: true, kind, permissions: canWrite ? ['resources.write'] : [] },
    global: { stubs: { Dialog: dialog } },
  })
  const button = (label: string) => view.findAll('button').find(item => item.text() === label)!
  const rowIds = () => view.findAll('tbody tr').map(row => row.get('td.identifier').text())
  return { view, api, data, button, rowIds }
}

it.each(['nat-ips', 'public-ips', 'private-ips'])('renders at most ten IP addresses per page by default on %s', async (kind) => {
  const { view, button, rowIds } = open(kind)
  try {
    await flushPromises()
    expect(rowIds()).toEqual(addresses.slice(0, 10).map(row => row.id))
    await button('下一页').trigger('click')
    expect(rowIds()).toEqual(addresses.slice(10, 20).map(row => row.id))
    await button('下一页').trigger('click')
    expect(rowIds()).toEqual(['ip-21', 'ip-22', 'ip-23', 'ip-24'])
    expect(button('下一页').attributes('disabled')).toBeDefined()
  }
  finally {
    view.unmount()
  }
})

it('filters all loaded IP addresses and resets pagination without downloading the list again', async () => {
  const { view, api, button, rowIds } = open()
  try {
    await flushPromises()
    expect(rowIds()).toHaveLength(10)
    await button('下一页').trigger('click')
    await view.get('[aria-label="搜索所属云主机"]').setValue('目标实例')
    await view.get('[role="search"]').trigger('submit')
    expect(rowIds()).toEqual(['ip-24'])
    expect(button('上一页').attributes('disabled')).toBeDefined()
    expect(api.listResources).toHaveBeenCalledTimes(1)

    await button('重置').trigger('click')
    expect(rowIds()).toEqual(addresses.slice(0, 10).map(row => row.id))
    await view.get('[aria-label="每页数量"]').setValue('20')
    expect(rowIds()).toEqual(addresses.slice(0, 20).map(row => row.id))
  }
  finally {
    view.unmount()
  }
})

it('selects only the current IP page and returns to the last available page after refresh', async () => {
  const { view, data, button, rowIds } = open('nat-ips', true)
  try {
    await flushPromises()
    expect(view.findAll('tbody tr')).toHaveLength(10)
    await view.get('thead input[type="checkbox"]').setValue(true)
    expect(view.findAll('tbody input[type="checkbox"]:checked')).toHaveLength(10)
    await button('下一页').trigger('click')
    expect(view.findAll('tbody input[type="checkbox"]:checked')).toHaveLength(0)
    expect(view.text()).toContain('已选 10 项')

    data.rows = addresses.slice(0, 3)
    await button('刷新').trigger('click')
    await flushPromises()
    expect(rowIds()).toEqual(['ip-1', 'ip-2', 'ip-3'])
    expect(button('上一页').attributes('disabled')).toBeDefined()
  }
  finally {
    view.unmount()
  }
})

it('filters the IP pool and submits numeric relationships from a transitional record', async () => {
  const api = {
    listResources: vi.fn(async (resource: string) => resource === 'ip-pools'
      ? [{ id: 31, name: '池一' }, { id: 32, name: '池二' }]
      : [
          { id: 101, ip: '192.0.2.4', netmask: '255.255.255.0', gateway: '192.0.2.1', poolId: '31', remark: '保留备注' },
          { id: 102, ip: '192.0.2.5', netmask: '255.255.255.0', gateway: '192.0.2.1', poolId: 32 },
        ]),
    updateResource: vi.fn().mockResolvedValue({}),
  }
  const view = mount(ResourceCatalogPage, {
    props: { api, active: true, kind: 'public-ips', permissions: ['resources.write'] },
    global: { stubs: { Dialog: dialog } },
  })
  await flushPromises()
  await view.get('[aria-label="IP 池"]').setValue('31')
  expect(view.findAll('tbody tr')).toHaveLength(1)
  expect(view.get('tbody').text()).toContain('池一')
  expect(view.findAll('thead th').map(cell => cell.text())).not.toContain('备注')
  await view.findAll('button').find(button => button.text() === '编辑')!.trigger('click')
  const edit = view.get('form.dialog-form')
  await edit.get('select').setValue('32')
  await edit.trigger('submit')
  expect(api.updateResource).toHaveBeenCalledWith('public-ips', 101, expect.objectContaining({ poolId: 32, remark: '保留备注' }))
  view.unmount()
})
