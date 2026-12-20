// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import NodesPage from '../src/pages/NodesPage.vue'

const legacyDeployment = { managedHosts: vi.fn().mockRejectedValue(Object.assign(new Error('接口未找到'), { status: 404 })) }

it('renames a paired host and restores its reported name without editing a legacy node', async () => {
  const host = { id: 7, name: 'WIN-LAB', reportedName: 'WIN-LAB', platform: 'hyperv', online: false }
  const api = {
    nodes: vi.fn().mockResolvedValue([]),
    managedHosts: async () => [{ ...host }],
    setHostName: vi.fn(async (_id, name) => { host.name = name || host.reportedName }),
  }
  const root = mount(NodesPage, {
    props: { api, active: true, permissions: ['nodes.read', 'nodes.write'] },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' } } },
  })
  const button = (label: string) => root.findAll('button').find(item => item.text() === label)!
  try {
    await flushPromises()
    await root.get('button[title="修改节点名称"]').trigger('click')
    await root.get('input[placeholder="WIN-LAB"]').setValue(' 晋中 R620 ')
    await button('保存').trigger('click')
    await flushPromises()
    expect(api.setHostName).toHaveBeenCalledWith(7, '晋中 R620')
    expect(root.get('tbody tr').text()).toContain('晋中 R620')
    await root.get('button[title="修改节点名称"]').trigger('click')
    await button('恢复原名').trigger('click')
    await button('保存').trigger('click')
    await flushPromises()
    expect(api.setHostName).toHaveBeenLastCalledWith(7, '')
    expect(root.emitted('hostRenamed')).toEqual([[7, '晋中 R620'], [7, 'WIN-LAB']])
  }
  finally {
    root.unmount()
  }
})

it('queries nodes by line and confirms a batch delete before deleting the selected node', async () => {
  const rows = [
    { id: 'test-one', name: '物理节点 1', type: 'kvm', options: { line_name: '电信' } },
    { id: 'test-two', name: '物理节点 2', type: 'kvm', options: { line_name: '联通' } },
  ]
  const api = {
    ...legacyDeployment,
    nodes: vi.fn().mockResolvedValue(rows),
    deleteNode: vi.fn().mockResolvedValue({}),
  }
  const wrapper = mount(NodesPage, {
    props: { api, active: true, permissions: ['nodes.read', 'nodes.write', 'instances.read'] },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' } } },
  })
  await flushPromises()
  await wrapper.get('[aria-label="筛选线路"]').setValue('联通')
  await wrapper.get('[role="search"]').trigger('submit')
  expect(wrapper.findAll('tbody tr')).toHaveLength(1)
  await wrapper.findAll('button').find(button => button.text() === '云主机')!.trigger('click')
  expect(wrapper.emitted('openNodeNetworkMonitor')).toEqual([['test-two', '物理节点 2']])
  await wrapper.get('[aria-label="选择全部节点"]').setValue(true)
  await wrapper.findAll('button').find(button => button.text().includes('批量删除'))!.trigger('click')
  expect(api.deleteNode).not.toHaveBeenCalled()
  await wrapper.findAll('button').find(button => button.text() === '确认删除')!.trigger('click')
  await flushPromises()
  expect(api.deleteNode.mock.calls).toEqual([['test-two']])
  wrapper.unmount()
})

it('continues the selected nodes after a forwarding request fails and displays both outcomes', async () => {
  const api = {
    ...legacyDeployment,
    nodes: vi.fn().mockResolvedValue([
      { id: 'test-one', name: '物理节点 1', type: 'kvm' },
      { id: 'test-two', name: '物理节点 2', type: 'kvm' },
    ]),
    instances: vi.fn().mockResolvedValue([{ id: 41, name: '云主机一' }]),
    reapplyNodeNetworkRules: vi.fn()
      .mockRejectedValueOnce(new Error('节点未响应'))
      .mockResolvedValueOnce([{ instanceId: '41', ruleId: 'rule-one', task: { state: 'succeeded' } }]),
  }
  const wrapper = mount(NodesPage, {
    props: { api, active: true, permissions: ['nodes.read', 'nodes.write', 'instances.read'] },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' } } },
  })
  await flushPromises()
  await wrapper.get('[aria-label="选择全部节点"]').setValue(true)
  await wrapper.findAll('button').find(button => button.text() === '批量下发转发规则')!.trigger('click')
  expect(api.reapplyNodeNetworkRules).not.toHaveBeenCalled()
  await wrapper.findAll('button').find(button => button.text() === '开始下发')!.trigger('click')
  await flushPromises()
  expect(api.reapplyNodeNetworkRules.mock.calls).toEqual([['test-one'], ['test-two']])
  expect(wrapper.get('[role="alert"]').text()).toContain('物理节点 1：节点未响应')
  expect(wrapper.get('.dialog-form table').text()).toContain('云主机一')
  expect(wrapper.get('.dialog-form table').text()).not.toContain('41')
  wrapper.unmount()
})

it('submits the six-digit host pairing code as a string and shows the connected host', async () => {
  const api = {
    listResources: vi.fn(async (kind: string) => kind === 'areas' ? [{ id: '3', name: '地区' }] : [{ id: '5', areaId: '3', name: '线路' }]),
    nodes: vi.fn().mockResolvedValue([]),
    managedHosts: vi.fn()
      .mockResolvedValueOnce([])
      .mockResolvedValue([{ id: 17, name: 'R620', platform: 'hyperv', online: true }]),
    pairHost: vi.fn().mockResolvedValue({ pairingId: 8 }),
    hostPairing: vi.fn().mockResolvedValue({ hostId: 17, online: true }),
  }
  const root = mount(NodesPage, {
    props: { api, active: true, permissions: ['nodes.read', 'nodes.write', 'resources.read'] },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' } } },
  })
  try {
    await flushPromises()
    await root.findAll('button').find(button => button.text() === '添加宿主机')!.trigger('click')
    await flushPromises()
    await root.get('[aria-label="配对地区"]').setValue('3')
    await root.get('[aria-label="配对线路"]').setValue('5')
    const input = root.get('input[autocomplete="one-time-code"]')
    await input.setValue('001234')
    await input.element.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flushPromises()
    expect(api.pairHost).toHaveBeenCalledWith('001234', { areaId: 3, lineId: 5, nodeId: 0 })
    expect(api.hostPairing).toHaveBeenCalledWith(8)
    expect(root.get('tbody tr').text()).toContain('R620')
    expect(root.get('tbody tr').text()).toContain('在线')
  }
  finally {
    root.unmount()
  }
})

it('fetches the selected node key in the edit dialog and sends only a replacement when supplied', async () => {
  const rows = [{ id: 'node-1', name: '物理节点', type: 'kvm', url: 'https://node.example.com' }]
  const api = {
    ...legacyDeployment,
    nodes: vi.fn().mockResolvedValue(rows),
    nodeCredentials: vi.fn().mockResolvedValue({ apiKey: 'example-original-key' }),
    updateNode: vi.fn().mockResolvedValue({}),
  }
  const wrapper = mount(NodesPage, {
    props: { api, active: true, permissions: ['nodes.read', 'nodes.write'] },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' } } },
  })
  const button = (text: string) => wrapper.findAll('button').find(button => button.text() === text)!
  const keyInput = () => wrapper.get<HTMLInputElement>('input[name="apiKey"]')
  await flushPromises()
  expect(api.nodeCredentials).not.toHaveBeenCalled()
  await button('编辑').trigger('click')
  await flushPromises()
  expect(api.nodeCredentials.mock.calls).toEqual([['node-1']])
  expect(keyInput().attributes('type')).toBe('password')
  expect(keyInput().element.value).toBe('example-original-key')
  await button('显示密钥').trigger('click')
  expect(keyInput().attributes('type')).toBe('text')
  expect(keyInput().element.value).toBe('example-original-key')
  await button('隐藏密钥').trigger('click')
  expect(keyInput().attributes('type')).toBe('password')
  await wrapper.get('form.node-form').trigger('submit')
  await flushPromises()

  await button('编辑').trigger('click')
  await flushPromises()
  await keyInput().setValue('')
  await wrapper.get('form.node-form').trigger('submit')
  await flushPromises()

  await button('编辑').trigger('click')
  await flushPromises()
  expect(keyInput().attributes('type')).toBe('password')
  await keyInput().setValue('example-replacement-key')
  await wrapper.get('form.node-form').trigger('submit')
  await flushPromises()
  expect(api.updateNode.mock.calls.map(([id, payload]) => [id, payload.apiKey])).toEqual([
    ['node-1', ''],
    ['node-1', ''],
    ['node-1', 'example-replacement-key'],
  ])
  wrapper.unmount()
})

it('keeps a late credential response out of a different node edit dialog', async () => {
  const rows = [
    { id: 'node-1', name: '物理节点 1', type: 'kvm' },
    { id: 'node-2', name: '物理节点 2', type: 'kvm' },
  ]
  let finishFirst!: (credentials: { apiKey: string }) => void
  const api = {
    ...legacyDeployment,
    nodes: vi.fn().mockResolvedValue(rows),
    nodeCredentials: vi.fn()
      .mockImplementationOnce(() => new Promise((resolve) => { finishFirst = resolve }))
      .mockResolvedValueOnce({ apiKey: 'second-key' }),
  }
  const wrapper = mount(NodesPage, {
    props: { api, active: true, permissions: ['nodes.read', 'nodes.write'] },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' } } },
  })
  const buttons = (text: string) => wrapper.findAll('button').filter(button => button.text() === text)
  await flushPromises()
  await buttons('编辑')[0].trigger('click')
  await buttons('取消')[0].trigger('click')
  await buttons('编辑')[1].trigger('click')
  await flushPromises()
  finishFirst({ apiKey: 'first-key' })
  await flushPromises()
  expect(wrapper.get<HTMLInputElement>('input[name="apiKey"]').element.value).toBe('second-key')
  wrapper.unmount()
})

it('preserves numeric line and IP pool choices when editing a node', async () => {
  const api = {
    ...legacyDeployment,
    nodes: vi.fn().mockResolvedValue([
      { id: 31, name: '物理节点', type: 'kvm', url: 'https://node.example.com', options: { line_id: '41', ip_pool_id: 61, line_name: '线路一', ip_pool_name: '池一' } },
    ]),
    listResources: vi.fn().mockImplementation((kind: string) => Promise.resolve(kind === 'lines'
      ? [{ id: 41, name: '线路一' }, { id: 42, name: '线路二' }]
      : [{ id: 61, name: '池一' }, { id: 62, name: '池二' }])),
    nodeCredentials: vi.fn().mockResolvedValue({ apiKey: 'node-key' }),
    updateNode: vi.fn().mockResolvedValue({}),
  }
  const wrapper = mount(NodesPage, {
    props: { api, active: true, permissions: ['nodes.read', 'nodes.write'] },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' } } },
  })
  await flushPromises()
  await wrapper.findAll('button').find(button => button.text() === '编辑')!.trigger('click')
  await flushPromises()
  const form = wrapper.get('form.node-form')
  const line = form.findAll('select').find(select => select.find('option[value="42"]').exists())!
  const pool = form.findAll('select').find(select => select.find('option[value="62"]').exists())!
  expect(line.findAll('option[value="41"]')).toHaveLength(1)
  expect(pool.findAll('option[value="61"]')).toHaveLength(1)
  await line.setValue('42')
  await pool.setValue('62')
  await form.trigger('submit')
  expect(api.updateNode).toHaveBeenCalledExactlyOnceWith(31, expect.objectContaining({
    options: expect.objectContaining({ line_id: 42, line_name: '线路二', ip_pool_id: 62, ip_pool_name: '池二' }),
  }))
  wrapper.unmount()
})

it('shows only the clicked node hosts in the host count dialog', async () => {
  const api = {
    ...legacyDeployment,
    nodes: vi.fn().mockResolvedValue([{ id: 31, name: '节点 A', type: 'kvm', instanceCount: 1 }]),
    instances: vi.fn().mockResolvedValue([
      { id: 101, nodeId: '31', name: '本节点实例' },
      { id: 102, nodeId: 32, name: '其他节点实例' },
    ]),
  }
  const wrapper = mount(NodesPage, {
    props: { api, active: true, permissions: ['nodes.read', 'instances.read'] },
    global: { stubs: { Dialog: { props: ['open', 'title'], template: '<section v-if="open" :aria-label="title"><slot /></section>' } } },
  })
  await flushPromises()
  await wrapper.get('button[aria-label="查看节点 A 的云主机"]').trigger('click')
  await flushPromises()
  const hosts = wrapper.get('[aria-label="云主机"] tbody')
  expect(hosts.text()).toContain('本节点实例')
  expect(hosts.text()).not.toContain('其他节点实例')
  expect(hosts.findAll('td').map(cell => cell.text())).not.toContain('101')
  wrapper.unmount()
})
