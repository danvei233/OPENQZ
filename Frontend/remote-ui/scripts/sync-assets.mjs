import { createHash } from 'node:crypto'
import { readFileSync, writeFileSync } from 'node:fs'
import { strict as assert } from 'node:assert'

const root = new URL('../../portal/public/remote/', import.meta.url)
const read = path => readFileSync(new URL(path, root), 'utf8')
const js = read('windows/client.js')
const css = read('windows/main.css')
const scope = css.match(/\.gesture-plane\[(data-v-[a-f0-9]+)\]/)?.[1]
assert(scope && js.includes(scope), '远程手势层的脚本与样式版本不匹配')
for (const id of new Set(css.match(/data-v-[a-f0-9]+/g))) {
  assert(js.includes(id), `远程样式 ${id} 缺少对应组件`)
}
const version = createHash('sha256').update(js).update(css).digest('hex').slice(0, 16)
for (const protocol of ['rdp', 'vnc', 'ssh']) {
  const path = `${protocol}/index.html`
  const html = read(path)
  const next = html.replace(/(\.\.\/windows\/(?:main\.css|client\.js))(?:\?v=[\w-]+)?(?=")/g, `$1?v=${version}`)
  for (const asset of ['main.css', 'client.js']) {
    assert(next.includes(`../windows/${asset}?v=${version}"`), `${path} 缺少 ${asset}`)
  }
  if (process.argv.includes('--check')) assert.equal(next === html, true, `${path} 远程资源版本过期`)
  else if (html !== next) writeFileSync(new URL(path, root), next)
}
console.log(`remote-ui ${version} ${scope}`)
