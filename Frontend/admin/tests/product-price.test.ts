// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import CatalogPage from '../src/pages/CatalogPage.vue'

it('shows local templates and saves a monthly price when editing or creating a product', async () => {
  const product = { id: '81', name: '默认开通模板', cpu: 2, memoryGB: 4 }
  const api = {
    listResources: vi.fn().mockResolvedValue([product]),
    createResource: vi.fn(),
    updateResource: vi.fn(),
  }
  const view = mount(CatalogPage, {
    props: { api, active: true, kind: 'products', permissions: ['resources.write'] },
    global: { stubs: { Dialog: { props: ['open'], template: '<section v-if="open"><slot /></section>' }, ConfirmDialog: true } },
  })
  await flushPromises()
  expect(view.get('tbody').text()).toContain('仅本地')
  const click = (name: string) => view.findAll('button').find(button => button.text() === name)!.trigger('click')
  await click('编辑')
  const price = () => view.get<HTMLInputElement>('input[inputmode="decimal"]')
  expect(price().element.value).toBe('0')
  await price().setValue('19.90')
  api.listResources.mockResolvedValue([{ ...product, price: 19.9 }])
  await view.get('form.dialog-form').trigger('submit')
  await flushPromises()
  expect(api.updateResource).toHaveBeenCalledWith('products', '81', expect.objectContaining({ price: '19.90' }))
  expect(view.get('tbody').text()).toContain('¥19.90')
  expect(view.get('tbody').text()).not.toContain('仅本地')
  await click('新增')
  expect(price().element.value).toBe('0')
  await view.get('form.dialog-form input[type="text"]').setValue('通用')
  const large = '99999999999999.99'
  await price().setValue(large)
  api.listResources.mockResolvedValue([{ ...product, price: large }])
  await view.get('form.dialog-form').trigger('submit')
  await flushPromises()
  expect(api.createResource).toHaveBeenCalledWith('products', expect.objectContaining({ name: '通用', price: large }))
  expect(view.get('tbody').text()).toContain(`¥${large}`)
  view.unmount()
})
