// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { defineComponent, h, onUnmounted, ref } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

import Dialog from '../src/components/ui/Dialog.vue'
import WorkspaceView from '../src/components/WorkspaceView.vue'

it('keeps list drafts and scroll, and preserves two independent instance frames', async () => {
  const Nodes = defineComponent({
    props: ['api', 'active'],
    template: '<section><h1>节点</h1><input aria-label="节点草稿"></section>',
  })
  const Admins = defineComponent({ props: ['api', 'active'], template: '<h1>管理员</h1>' })
  const Instance = defineComponent({
    template: '<h1>Legacy detail</h1>',
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/nodes', component: Nodes, meta: { section: 'nodes' } },
      { path: '/admins', component: Admins, meta: { section: 'admins' } },
      { path: '/instance/:id', component: Instance, meta: { section: 'instance' } },
    ],
  })
  await router.push('/nodes')
  const tabs = [
    { key: 'nodes' },
    { key: 'admins' },
    { key: 'instance:one', section: 'instance', instanceId: 'one', title: '实例一' },
    { key: 'instance:two', section: 'instance', instanceId: 'two', title: '实例二' },
  ]
  const view = mount(WorkspaceView, {
    props: { api: {}, tabs, generations: {}, mode: 'light', permissions: ['instances.read'] },
    global: { plugins: [router] },
  })
  await view.get('input').setValue('待填写节点')
  const nodePane = view.get('[data-workspace="nodes"]').element as HTMLElement
  nodePane.scrollTop = 250
  await router.push('/admins')
  await flushPromises()
  expect(view.get('h1').text()).toBe('管理员')
  const adminPane = view.get('[data-workspace="admins"]').element as HTMLElement
  adminPane.scrollTop = 100
  nodePane.scrollTop = 0 // Scroll can reset when KeepAlive detaches the inactive page.
  await router.push('/nodes')
  await flushPromises()
  expect(view.get('input').element.value).toBe('待填写节点')
  expect(nodePane.scrollTop).toBe(250)
  await router.push('/instance/one')
  await flushPromises()
  const one = view.get('iframe[title="云主机 实例一"]').element
  expect((view.get('[data-workspace="instance:one"]').element as HTMLElement).style.display).not.toBe('none')
  await router.push('/instance/two')
  await flushPromises()
  const two = view.get('iframe[title="云主机 实例二"]').element
  expect(two).not.toBe(one)
  expect((view.get('[data-workspace="instance:one"]').element as HTMLElement).style.display).toBe('none')
  expect((view.get('[data-workspace="instance:two"]').element as HTMLElement).style.display).not.toBe('none')
  await router.push('/instance/one')
  await flushPromises()
  expect(view.get('iframe[title="云主机 实例一"]').element).toBe(one)
  const originalPaneOrder = view.findAll('[data-workspace]').map(pane => pane.element)
  await view.setProps({ tabs: [tabs[0]!, tabs[1]!, tabs[3]!, tabs[2]!] })
  expect(view.findAll('[data-workspace]').map(pane => pane.element)).toEqual(originalPaneOrder)
  await view.setProps({ generations: { 'instance:one': 1 } })
  expect(view.get('iframe[title="云主机 实例一"]').element).not.toBe(one)
  expect(view.get('iframe[title="云主机 实例二"]').element).toBe(two)
  await router.push('/admins')
  await flushPromises()
  expect(adminPane.scrollTop).toBe(100)
  view.unmount()
})

it('hides the previous workspace dialog without losing its draft', async () => {
  const Nodes = defineComponent({
    components: { Dialog },
    props: ['api', 'active'],
    setup() {
      return { open: ref(true), draft: ref('') }
    },
    template: '<Dialog v-model:open="open" title="编辑节点" description="节点设置"><input v-model="draft" aria-label="窗体草稿"></Dialog>',
  })
  const Admins = defineComponent({ props: ['api', 'active'], template: '<h1>管理员</h1>' })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/nodes', component: Nodes, meta: { section: 'nodes' } },
      { path: '/admins', component: Admins, meta: { section: 'admins' } },
    ],
  })
  await router.push('/nodes')
  const view = mount(WorkspaceView, {
    attachTo: document.body,
    props: { api: {}, tabs: [{ key: 'nodes' }, { key: 'admins' }], generations: {}, mode: 'light', permissions: [] },
    global: { plugins: [router] },
  })
  try {
    await flushPromises()
    const input = document.querySelector<HTMLInputElement>('[aria-label="窗体草稿"]')!
    input.value = '正在编辑'
    input.dispatchEvent(new Event('input'))

    await router.push('/admins')
    await flushPromises()
    expect(document.querySelector('[role="dialog"]')).toBeNull()

    await router.push('/nodes')
    await flushPromises()
    expect(document.querySelector<HTMLInputElement>('[aria-label="窗体草稿"]')?.value).toBe('正在编辑')
  }
  finally {
    view.unmount()
  }
})

it('applies an instance theme request to both the active and background frames', async () => {
  const Instance = { template: '<h1>Instance</h1>' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/instance/:id', component: Instance, meta: { section: 'instance' } }],
  })
  await router.push('/instance/one')
  const tabs = [
    { key: 'instance:one', section: 'instance', instanceId: 'one', title: '实例一' },
    { key: 'instance:two', section: 'instance', instanceId: 'two', title: '实例二' },
  ]
  const api = { createInstanceEmbedSession: vi.fn().mockResolvedValue({ token: 'session', expiresAt: new Date(Date.now() + 60000).toISOString() }) }
  const mode = ref('dark')
  const view = mount(defineComponent({
    setup: () => () => h(WorkspaceView, {
      api,
      tabs,
      generations: {},
      mode: mode.value,
      permissions: ['instances.read'],
      onThemeChange: (value: string) => { mode.value = value },
    }),
  }), { global: { plugins: [router] } })
  try {
    const frames = view.findAll('iframe').map(frame => frame.element)
    const sources = frames.map((frame) => {
      const target = { postMessage: vi.fn() }
      Object.defineProperty(frame, 'contentWindow', { value: target })
      return target
    })
    function message(index: number, type: string, mode?: string, origin = new URL(frames[index]!.src).origin) {
      window.dispatchEvent(new MessageEvent('message', {
        origin,
        source: sources[index] as unknown as Window,
        data: { type: `openqz:instance-embed:${type}`, mode },
      }))
    }
    message(0, 'ready')
    await router.push('/instance/two')
    message(1, 'ready')
    await flushPromises()

    message(0, 'theme-request', 'light')
    message(1, 'theme-request', 'light', 'https://elsewhere.example')
    message(1, 'theme-request', 'auto')
    expect(mode.value).toBe('dark')

    message(1, 'theme-request', 'light')
    await flushPromises()
    expect(mode.value).toBe('light')
    for (const [index, source] of sources.entries()) {
      expect(source.postMessage).toHaveBeenCalledWith(
        { type: 'openqz:instance-embed:theme', mode: 'light' },
        new URL(frames[index]!.src).origin,
      )
    }
  }
  finally {
    view.unmount()
  }
})

it('disposes a closed background page and refreshes only the active workspace', async () => {
  let disposed = 0
  const Page = defineComponent({
    props: ['api', 'active'],
    setup() {
      const draft = ref('')
      onUnmounted(() => disposed++)
      return { draft }
    },
    template: '<input v-model="draft" aria-label="草稿">',
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['nodes', 'admins'].map(section => ({ path: `/${section}`, component: Page, meta: { section } })),
  })
  await router.push('/nodes')
  const tabs = [{ key: 'nodes' }, { key: 'admins' }]
  const view = mount(WorkspaceView, { props: { api: {}, tabs, generations: {}, mode: 'light', permissions: [] }, global: { plugins: [router] } })
  await view.get('input').setValue('节点草稿')
  await router.push('/admins')
  await flushPromises()
  await view.get('input').setValue('管理员草稿')
  await view.setProps({ generations: { admins: 1 } })
  expect(disposed).toBe(1)
  expect(view.get('input').element.value).toBe('')
  await router.push('/nodes')
  await flushPromises()
  expect(view.get('input').element.value).toBe('节点草稿')
  await view.setProps({ tabs: [tabs[0]] })
  expect(disposed).toBe(2)
  await view.setProps({ tabs })
  await router.push('/admins')
  await flushPromises()
  expect(view.get('input').element.value).toBe('')
  view.unmount()
})
