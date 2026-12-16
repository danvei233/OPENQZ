import test from 'node:test'
import assert from 'node:assert/strict'
import { buildShareInfoText } from '../src/mmui/utils/shareInfo.js'

test('embedded and standalone sharing include separate machine and OS logins', () => {
  const host = { name: 'machine-07', panelPassword: ' abc$ ', systemPassword: 'xyz!', remoteAddress: 'vm.test:3389' }
  const lines = buildShareInfoText(host, 'Administrator', 'https://panel.test:8080/').split('\n')
  for (const item of ['面板地址：https://panel.test:8080/', '面板账号：machine-07', '面板密码： abc$ ', '账号：Administrator', '密码：xyz!', '地址：vm.test:3389'])
    assert.ok(lines.includes(item))
  const missing = buildShareInfoText({ ...host, panelPassword: '' }, 'Administrator', 'https://panel.test/')
  assert.match(missing, /面板密码：未保存/)
  assert.doesNotMatch(missing, /面板密码：xyz!/)
})
