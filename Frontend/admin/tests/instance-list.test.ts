// @vitest-environment happy-dom
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

import InstanceBatchActions from '../src/pages/InstanceBatchActions.vue'
import InstancesPage from '../src/pages/InstancesPage.vue'
import OsFields from '../src/pages/OsFields.vue'

const dialog = { props: ['open', 'title'], template: '<section v-if="open" role="dialog" :aria-label="title"><slot name="header-actions" /><slot /></section>' }
const permissions = ['instances.read', 'instances.write', 'nodes.read', 'resources.read']

it('applies a node from the routed list and uses the separate edit and delete actions', async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/instances', component: InstancesPage, meta: { section: 'instances' } }],
  })
  await router.push('/instances?node=31')
  const secondInstance = { id: 102, name: '第二台', nodeId: 32, cpu: 2, memoryMB: 2048, diskGB: 0, remark: '已登记' }
  const api = {
    instances: vi.fn().mockResolvedValue([
      { id: 101, name: '第一台', nodeId: 31 },
      secondInstance,
    ]),
    instance: vi.fn().mockResolvedValue(secondInstance),
    instanceCredentials: vi.fn().mockResolvedValue({ panelPassword: '', systemPassword: 'system-pass' }),
    updateInstancePanelPassword: vi.fn().mockResolvedValue({ ok: true }),
    updateInstanceSystemPassword: vi.fn().mockResolvedValue({ ok: true }),
    nodes: vi.fn().mockResolvedValue([{ id: 31, name: '节点一' }, { id: 32, name: '节点二' }]),
    deleteInstance: vi.fn().mockResolvedValue({ id: 'task', state: 'pending' }),
  }
  const wrapper = mount(InstancesPage, { props: { api, active: true, permissions }, global: { plugins: [router], stubs: { Dialog: dialog } } })
  await flushPromises()
  expect(wrapper.findAll('thead th').map(header => header.text())).not.toContain('ID')
  expect(wrapper.findAll('tbody td').map(cell => cell.text())).not.toContain('101')
  expect(wrapper.get('tbody').text()).toContain('第一台')
  expect(wrapper.get('tbody').text()).not.toContain('第二台')
  await router.push('/instances?node=32')
  await flushPromises()
  expect(wrapper.get('tbody').text()).toContain('第二台')
  await wrapper.get('[aria-label="编辑 第二台"]').trigger('click')
  await flushPromises()
  const editor = wrapper.get('[role="dialog"][aria-label="修改云主机"]')
  expect(wrapper.emitted('openInstance')).toBeUndefined()
  expect(api.instanceCredentials).toHaveBeenCalledWith(102)
  const panel = editor.get<HTMLInputElement>('#edit-vps-panel-password')
  const system = editor.get<HTMLInputElement>('#edit-vps-system-password')
  expect(system.attributes('type')).toBe('password')
  expect(system.element.value).toBe('system-pass')
  await editor.get('[aria-label="显示系统密码"]').trigger('click')
  expect(system.attributes('type')).toBe('text')
  await panel.setValue('new-panel-password')
  await editor.get('form').trigger('submit')
  await flushPromises()
  expect(api.updateInstancePanelPassword).toHaveBeenCalledExactlyOnceWith(102, 'new-panel-password')
  expect(api.updateInstanceSystemPassword).not.toHaveBeenCalled()
  expect(wrapper.find('[role="dialog"][aria-label="修改云主机"]').exists()).toBe(false)
  await wrapper.get('[aria-label="打开 第二台 控制台"]').trigger('click')
  expect(wrapper.emitted('openInstance')).toEqual([[102, '第二台']])
  await wrapper.get('[aria-label="删除 第二台"]').trigger('click')
  expect(api.deleteInstance).not.toHaveBeenCalled()
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()
  expect(api.deleteInstance.mock.calls).toEqual([[102]])
  await wrapper.setProps({ permissions: ['instances.read'] })
  expect(wrapper.find('[aria-label="打开 第二台 控制台"]').exists()).toBe(true)
  expect(wrapper.find('[aria-label="编辑 第二台"]').exists()).toBe(false)
  expect(wrapper.find('[aria-label="删除 第二台"]').exists()).toBe(false)
  wrapper.unmount()
})

it('keeps selections across pages and clears them when searching by an attached IP', async () => {
  const instances = Array.from({ length: 25 }, (_, index) => ({
    id: `id-${index}`,
    name: `vm-${index}`,
    nodeId: 'node',
    state: 'running',
    os: 'ubuntu',
    cpu: 1,
    memoryMB: 1024,
    diskGB: 20,
    ipAddresses: [`192.0.2.${index + 1}`],
  }))
  const api = {
    instances: vi.fn().mockResolvedValue(instances),
    nodes: vi.fn().mockResolvedValue([{ id: 'node', name: '物理节点', type: 'kvm' }]),
  }
  const wrapper = mount(InstancesPage, {
    props: { api, active: true, permissions },
    global: { stubs: { Dialog: dialog, InstanceBatchActions: true } },
  })
  await flushPromises()
  expect(wrapper.findAll('tbody tr')).toHaveLength(20)
  await wrapper.get('[aria-label="选择当前页全部实例"]').setValue(true)
  expect(wrapper.getComponent(InstanceBatchActions).props('instances')).toHaveLength(20)
  await wrapper.findAll('button').find(button => button.text() === '下一页')!.trigger('click')
  expect(wrapper.findAll('tbody tr')).toHaveLength(5)
  await wrapper.get('[aria-label="选择 vm-20"]').setValue(true)
  expect(wrapper.getComponent(InstanceBatchActions).props('instances')).toHaveLength(21)
  await wrapper.get('[aria-label="搜索实例"]').setValue('192.0.2.25')
  expect(wrapper.findAll('tbody tr')).toHaveLength(1)
  expect(wrapper.get('tbody').text()).toContain('vm-24')
  expect(wrapper.getComponent(InstanceBatchActions).props('instances')).toHaveLength(0)
  expect(wrapper.text()).toContain('第 1 / 1 页')
  wrapper.unmount()
})

it('opens the selected VM IP list as a modal and submits the selected numeric address', async () => {
  const api = {
    instances: vi.fn().mockResolvedValue([{ id: 101, name: '第一台', nodeId: 31 }]),
    nodes: vi.fn().mockResolvedValue([]),
    instanceNetwork: vi.fn().mockResolvedValue({
      interfaces: { eth1: { ip: '192.0.2.10', gateway: '192.0.2.1', netmask: '255.255.255.0' } },
      addresses: [{ id: 72, ip: '192.0.2.10', mac: '02:00:5e:10:00:00', kind: 'public-ips' }],
      available: [{ id: 73, ip: '192.0.2.11', netmask: '255.255.255.0' }],
    }),
    changeInstanceIP: vi.fn().mockResolvedValue({ state: 'succeeded' }),
  }
  const wrapper = mount(InstancesPage, {
    attachTo: document.body,
    props: { api, active: true, permissions },
  })
  try {
    const body = new DOMWrapper(document.body)
    await flushPromises()
    await wrapper.get('[aria-label="选择 第一台"]').setValue(true)
    await wrapper.findAll('button').find(button => button.text() === '设置 IP')!.trigger('click')
    await flushPromises()
    const network = body.get('[role="dialog"]')
    expect(network.text()).toContain('02:00:5e:10:00:00')
    expect(wrapper.emitted('openInstance')).toBeUndefined()
    await network.findAll('button').find(button => button.text() === '分配 IP')!.trigger('click')
    await flushPromises()
    const picker = body.findAll('[role="dialog"]').find(item => item.find('select').exists())!
    await picker.get('select[aria-label="选择 IP 地址"]').setValue('73')
    await picker.findAll('button').find(button => button.text() === '确认')!.trigger('click')
    expect(api.changeInstanceIP).toHaveBeenCalledExactlyOnceWith(101, 'add', 73)
  }
  finally {
    wrapper.unmount()
  }
})

it('shows each batch outcome and continues after one instance fails', async () => {
  const api = {
    act: vi.fn()
      .mockResolvedValueOnce({ id: 'task-one', state: 'succeeded' })
      .mockRejectedValueOnce(new Error('节点拒绝操作'))
      .mockResolvedValueOnce({ id: 'task-three', state: 'pending' }),
  }
  const wrapper = mount(InstanceBatchActions, {
    props: {
      api,
      nodes: [],
      instances: [{ id: 'one', name: '第一台' }, { id: 'two', name: '第二台' }, { id: 'three', name: '第三台' }],
    },
    global: { stubs: { Dialog: dialog } },
  })
  await wrapper.findAll('button').find(button => button.text() === '正常关机')!.trigger('click')
  expect(api.act).not.toHaveBeenCalled()
  await wrapper.get('form.dialog-form').trigger('submit')
  await flushPromises()
  expect(api.act.mock.calls).toEqual([
    ['one', { action: 'stop' }],
    ['two', { action: 'stop' }],
    ['three', { action: 'stop' }],
  ])
  const results = wrapper.get('[aria-label="批量操作结果"]').text()
  expect(results).toContain('第一台')
  expect(results).toContain('task-one')
  expect(results).toContain('第二台 · 节点拒绝操作')
  expect(results).toContain('task-three')
  expect(wrapper.emitted('complete')).toHaveLength(1)
  wrapper.unmount()
})

it('opens an instance with a selected line, node, image, and address from the pool', async () => {
  localStorage.removeItem('openqz.provision-layout')
  const catalog = {
    lines: [
      { id: 41, name: '线路一', imageIds: ['51', 53, 'deprecated'], snapshotNum: 3, backupNum: 2, portNum: 6, domainNum: 3 },
      { id: 42, name: '线路二', imageIds: [52], snapshotNum: 1, backupNum: 0, portNum: 2, domainNum: 0 },
      { id: 'disabled-line', name: '停用线路', disabled: true, imageIds: [] },
    ],
    images: [
      { id: 51, name: 'Ubuntu 24.04', fileName: 'ubuntu-2404', osType: 'ubuntu' },
      { id: 52, name: 'Debian 12', fileName: 'debian-12', osType: 'debian' },
      { id: 53, name: 'Windows Server 2022', fileName: 'windows-2022', osType: 'windows' },
      { id: 'deprecated', name: '停用镜像', fileName: 'deprecated', osType: 'ubuntu', disabled: true },
    ],
    products: [
      { id: 61, name: '仅系统盘', price: 19.9, cpu: 1, memoryGB: 1, dataDiskGB: 0, portNum: 17, domainNum: 15 },
      { id: 62, name: '本地模板', cpu: 2, memoryGB: 4 },
    ],
  }
  const api = {
    instances: vi.fn().mockResolvedValue([]),
    nodes: vi.fn().mockResolvedValue([
      { id: 31, name: '节点一', type: 'kvm', options: { line_id: '41', cpu_limit: 62, os_iops_max: 321, bandwidth_in: 80, host_cpu_cores: 16, host_bandwidth_mbps: 100 } },
      { id: 32, name: '节点二', type: 'hyperv', options: { line_id: 42, os_iops_max: 999 } },
      { id: 33, name: '停用节点', type: 'kvm', options: { line_id: 41, state: 2 } },
    ]),
    listResources: vi.fn().mockImplementation((kind: keyof typeof catalog) => Promise.resolve(catalog[kind])),
    nodeMonitor: vi.fn().mockResolvedValue({ cpuUsage: 99, memory: 16384, memoryUnit: 'MB', space: [{ name: 'data', size: 1000 }] }),
    instanceNetworkCandidates: vi.fn().mockResolvedValue({
      public: [{ id: 71, ip: '192.0.2.7' }],
      publicAvailable: 1,
      natAvailable: 1,
      privateAvailable: 1,
    }),
    createInstance: vi.fn().mockResolvedValue({ id: 'task', state: 'pending' }),
  }
  const wrapper = mount(InstancesPage, {
    props: { api, active: true, permissions },
    global: { stubs: { Dialog: dialog, InstanceBatchActions: true } },
  })
  await flushPromises()
  await wrapper.findAll('button').find(button => button.text().includes('开通实例'))!.trigger('click')
  await flushPromises()
  const create = wrapper.get('[role="dialog"][aria-label="开通实例"]')
  const click = (label: string) => create.findAll('button').find(button => button.text().trim() === label)!.trigger('click')
  const next = () => create.get('form').trigger('submit')
  expect(create.text()).toContain('线路一')
  expect(create.text()).toContain('线路二')
  await click('线路一')
  expect(create.get('[role="group"][aria-label="物理节点"] button').attributes('aria-pressed')).toBe('true')
  expect(create.text()).toContain('节点一')
  expect(create.text()).not.toContain('节点二')
  expect(create.text()).not.toContain('停用节点')
  await flushPromises()
  expect(api.instanceNetworkCandidates).toHaveBeenCalledExactlyOnceWith(31)
  await next()
  expect(create.get('[aria-label="规格模板"] button').attributes('aria-pressed')).toBe('true')
  expect(create.get('[aria-label="规格模板"] button').text()).toContain('¥19.90')
  expect(create.get('[aria-label="规格模板"]').text()).toContain('¥0.00')
  expect(create.get('aside[aria-label="配置概览"]').text()).toContain('¥19.90')
  expect(create.find('select').exists()).toBe(false)
  expect(create.get('[data-metric="cpu"]').text()).toContain('6.3%')
  expect(create.get('[data-metric="memory"]').text()).toContain('6.3%')
  expect(create.get('[data-metric="bandwidth"]').text()).toContain('2%')
  expect(create.get<HTMLInputElement>('input[aria-label="数据盘（GB）"]').element.value).toBe('0')
  const cpuPlus = create.get('[aria-label="增加CPU（核）"]')
  await cpuPlus.trigger('pointerdown', { button: 0, pointerId: 1, pointerType: 'mouse' })
  await cpuPlus.trigger('pointerup', { button: 0, pointerId: 1, pointerType: 'mouse' })
  expect(create.get('aside[aria-label="配置概览"]').text()).not.toContain('¥19.90')
  await create.get('input[placeholder="留空自动生成"]').setValue('vm-one')
  await click('半年')
  const date = create.get<HTMLInputElement>('#provision-expiry').element.value
  await next()
  expect(create.text()).toContain('Ubuntu 24.04')
  expect(create.text()).not.toContain('Debian 12')
  expect(create.text()).not.toContain('停用镜像')
  await create.get('[aria-label="系统类型"] button[aria-pressed="false"]').trigger('click')
  expect(create.get('[aria-label="Windows 具体系统"] button[aria-pressed="true"]').text()).toContain('Windows Server 2022')
  expect(create.find('[aria-label="Ubuntu 具体系统"]').exists()).toBe(false)
  await create.get('[aria-label="系统类型"] button[aria-pressed="false"]').trigger('click')
  await click('Ubuntu 24.04')
  expect(create.get('aside[aria-label="配置概览"]').text()).toContain('操作系统Ubuntu 24.04')
  await next()
  expect(create.get('#provision-os-password').attributes('type')).toBe('password')
  await create.get('[aria-label="显示系统密码"]').trigger('click')
  expect(create.get('#provision-os-password').attributes('type')).toBe('text')
  await next()
  const hardware = create.get('[data-advanced-section="hardware"] button[data-state]')
  expect(hardware.attributes('aria-expanded')).toBe('false')
  await hardware.trigger('click')
  expect(hardware.attributes('aria-expanded')).toBe('true')
  await create.get('label:has(input[placeholder="沿用节点默认值"]) input').setValue('65')
  await hardware.trigger('click')
  expect(hardware.attributes('aria-expanded')).toBe('false')
  expect(api.createInstance).not.toHaveBeenCalled()
  await click('完整表单')
  expect(create.get<HTMLInputElement>('#provision-expiry').element.value).toBe(date)
  expect(create.get<HTMLSelectElement>('select[aria-label="IP 类型"]').element.value).toBe('nat')
  expect(create.get<HTMLInputElement>('input[aria-label="快照数量"]').element.value).toBe('3')
  expect(create.get<HTMLInputElement>('input[aria-label="备份数量"]').element.value).toBe('2')
  expect(create.get<HTMLInputElement>('input[aria-label="端口转发配额"]').element.value).toBe('6')
  expect(create.get<HTMLInputElement>('input[aria-label="域名转发配额"]').element.value).toBe('3')
  await create.get('select[aria-label="IP 类型"]').setValue('public')
  await create.get('select[aria-label="指定 IP"]').setValue('71')
  await next()
  await flushPromises()
  expect(api.createInstance).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({
    name: 'vm-one',
    nodeId: 31,
    cpu: 2,
    os: 'ubuntu-2404',
    osType: 'ubuntu',
    panelPassword: expect.stringMatching(/^.{8}$/),
    osPassword: expect.stringMatching(/^.{10}$/),
    expiresAt: expect.stringMatching(/Z$/),
    diskGB: 0,
    portLimit: 0,
    domainLimit: 0,
    configuration: expect.objectContaining({ cpu_limit: 65, os_iops_max: 321, bandwidth_in: 80 }),
    networkAllocation: { mode: 'public', primaryResourceId: 71 },
  }))
  expect(api.createInstance.mock.calls[0][0]).not.toHaveProperty('network')
  wrapper.unmount()
})

it('ignores stale address requests and asks for a new selection if an explicit address disappears', async () => {
  localStorage.removeItem('openqz.provision-layout')
  let finishFirst: (value: unknown) => void = () => {}
  const first = new Promise((resolve) => {
    finishFirst = resolve
  })
  const inventory = { publicAvailable: 1, natAvailable: 1, privateAvailable: 1 }
  const api = {
    instances: vi.fn().mockResolvedValue([]),
    nodes: vi.fn().mockResolvedValue([
      { id: 'one', name: '节点一', type: 'kvm', options: { line_id: 'line-one' } },
      { id: 'two', name: '节点二', type: 'hyperv', options: { line_id: 'line-two' } },
    ]),
    listResources: vi.fn().mockImplementation((kind: string) => Promise.resolve({
      lines: [
        { id: 'line-one', name: '线路一', imageIds: ['ubuntu'] },
        { id: 'line-two', name: '线路二', imageIds: ['debian'] },
      ],
      images: [
        { id: 'ubuntu', name: 'Ubuntu', fileName: 'ubuntu', osType: 'ubuntu' },
        { id: 'debian', name: 'Debian', fileName: 'debian', osType: 'debian' },
      ],
      products: [],
    }[kind])),
    instanceNetworkCandidates: vi.fn()
      .mockReturnValueOnce(first)
      .mockResolvedValueOnce({ ...inventory, public: [{ id: 'public-two', ip: '198.51.100.2' }] })
      .mockResolvedValueOnce({ ...inventory, public: [{ id: 'public-three', ip: '198.51.100.3' }] }),
    createInstance: vi.fn()
      .mockRejectedValueOnce(Object.assign(new Error('地址已被占用'), { status: 409 }))
      .mockResolvedValueOnce({ id: 'task', state: 'pending' }),
  }
  const wrapper = mount(InstancesPage, {
    props: { api, active: true, permissions },
    global: { stubs: { Dialog: dialog, InstanceBatchActions: true } },
  })
  await wrapper.findAll('button').find(button => button.text().includes('开通实例'))!.trigger('click')
  await flushPromises()
  const create = wrapper.get('[role="dialog"][aria-label="开通实例"]')
  const press = (label: string) => create.findAll('button').find(button => button.text().startsWith(label))!.trigger('click')
  await press('完整表单')
  await press('线路一')
  await press('Ubuntu')
  await press('线路二')
  expect(create.text()).not.toContain('Ubuntu')
  await press('Debian')
  await create.get('select[aria-label="IP 类型"]').setValue('public')
  const address = create.get<HTMLSelectElement>('select[aria-label="指定 IP"]')
  finishFirst({ ...inventory, public: [{ id: 'public-one', ip: '198.51.100.1' }] })
  await flushPromises()
  expect(address.text()).not.toContain('198.51.100.1')
  expect(address.text()).toContain('198.51.100.2')
  await address.setValue('public-two')
  await create.get('form').trigger('submit')
  await flushPromises()
  expect(api.instanceNetworkCandidates.mock.calls).toEqual([['one'], ['two'], ['two']])
  expect(create.text()).toContain('地址已被占用')
  expect(address.text()).toContain('198.51.100.3')
  await create.get('form').trigger('submit')
  expect(api.createInstance).toHaveBeenCalledTimes(1)
  expect(create.text()).toContain('之前选择的 IP 已不可用')
  await create.get('select[aria-label="IP 类型"]').setValue('nat')
  await create.get('form').trigger('submit')
  await flushPromises()
  expect(api.createInstance).toHaveBeenLastCalledWith(expect.objectContaining({
    name: expect.stringMatching(/^vm-[a-f0-9]{14}$/),
    networkAllocation: { mode: 'nat' },
  }))
  wrapper.unmount()
})

it('isolates legacy and managed guests and binds provisioning to the exact resource node', async () => {
  const api = {
    instances: async () => [{ id: 1, nodeId: 31, name: 'old-guest' }, { id: 2, nodeId: 31, controllerHostId: 1, name: 'new-guest' }],
    nodes: async () => [{ id: 31, name: 'resource', type: 'kvm', options: { line_id: '41' } }],
    managedHosts: async () => [
      { id: 1, platform: 'kvm', name: 'matched', nodeId: 31, lineId: 41, online: true },
      { id: 2, platform: 'kvm', name: 'different', nodeId: 32, lineId: 41, online: true },
    ],
    listResources: async (kind: string) => kind === 'lines' ? [{ id: 41, name: 'test-line' }] : [],
    hostTemplates: vi.fn().mockResolvedValue([{ id: 'media-92', name: 'Managed Debian 12', fileName: 'debian12-guest.qcow2', osType: 'debian' }, { id: 'media-93', name: 'Enterprise 10', family: 'AlmaLinux', fileName: 'almalinux10-guest.qcow2', osType: 'centos' }]),
    hostQuery: vi.fn(async (_id, { action }) => ({ state: 'succeeded', result: action === 'network.catalog' ? [{ id: 9, role: 'nat', ipSource: 'line' }] : action === 'storage.pools' ? [{ poolId: 10, available: 1 }] : { items: [] } })),
    instanceNetworkCandidates: vi.fn().mockResolvedValue({ cidr: '10.2.0.0/24', natAvailable: 88 }),
  }
  const w = mount(InstancesPage, { props: { api, active: true, permissions: [...permissions, 'nodes.write'] }, global: { stubs: { Dialog: dialog, InstanceBatchActions: true } } })
  await flushPromises()
  const filter = w.get('select[aria-label="筛选物理节点"]')
  await filter.setValue('host-1')
  expect(w.text()).toContain('new-guest')
  expect(w.text()).not.toContain('old-guest')
  await filter.setValue('31')
  expect(w.text()).not.toContain('new-guest')
  expect(w.text()).toContain('old-guest')
  await filter.setValue('host-1')
  await w.findAll('button').find(b => b.text().includes('开通实例'))!.trigger('click')
  await flushPromises()
  const view = w.get('[role="dialog"]')
  await view.findAll('button').find(b => b.text().trim() === 'test-line')!.trigger('click')
  await flushPromises()
  expect(view.text()).toContain('matched')
  expect(view.text()).not.toContain('different')
  expect(api.hostTemplates).toHaveBeenCalledWith('1')
  await view.findAll('button').find(b => b.text().includes('完整表单'))!.trigger('click')
  expect(view.text()).toContain('AlmaLinux')
  expect(view.text()).toContain('almalinux10-guest.qcow2')
  await view.findAll('button').find(b => b.text().includes('Debian'))!.trigger('click')
  expect(view.text()).toContain('Managed Debian 12')
  api.hostTemplates.mockResolvedValue([])
  await view.findAll('button').find(b => b.text().includes('刷新模板'))!.trigger('click')
  await flushPromises()
  expect(view.text()).not.toContain('Managed Debian 12')
  expect(view.text()).toContain('10.2.0.0/24')
  expect(api.instanceNetworkCandidates).toHaveBeenCalledExactlyOnceWith(31, '1', '9')
  w.unmount()
})

it('only accepts the host template and its actual OS type on managed reinstall', async () => {
  const form = { os: '', osType: '', osPassword: '' }
  const w = mount(OsFields, { props: { managed: true, modelValue: form, images: [{ id: 'media-8073849221376656916', name: 'Windows 10', fileName: 'windows10-guest.qcow2', osType: 'windows' }] } })
  expect(w.find('input[pattern]').exists()).toBe(false)
  expect(w.text()).toContain('windows10-guest.qcow2')
  await w.get('select').setValue('media-8073849221376656916')
  expect(form).toMatchObject({ os: 'windows10-guest.qcow2', osType: 'windows' })
  await w.get('select').setValue('')
  expect(form.os).toBe('')
  w.unmount()
})
