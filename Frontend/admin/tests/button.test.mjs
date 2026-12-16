// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'

import Button from '../src/components/ui/Button.vue'

it('ordinary buttons do not submit forms unless explicitly requested', () => {
  expect(mount(Button).attributes('type')).toBe('button')
  expect(mount(Button, { props: { type: 'submit' } }).attributes('type')).toBe('submit')
})
