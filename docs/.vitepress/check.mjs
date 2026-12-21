import { readFileSync, readdirSync, existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { join } from 'node:path'
import { base, pages } from './catalog.mjs'

const out = fileURLToPath(new URL('./dist/', import.meta.url))
const paths = readdirSync(out, { recursive: true }).filter(path => path.endsWith('.html'))
const expected = new Set([...pages, '404'].map(name => name + '.html'))
const issues = new Set()
const contents = new Map()
for (const path of paths) {
  if (!expected.delete(path)) issues.add('未登记的公开页面：' + path)
  contents.set(path, readFileSync(join(out, path), 'utf8'))
}
for (const path of expected) issues.add('缺少页面：' + path)
for (const [, location] of readFileSync(join(out, 'sitemap.xml'), 'utf8').matchAll(/<loc>([^<]+)<\/loc>/g)) {
  const path = new URL(location).pathname
  if (!path.startsWith(base) || !contents.has(path.slice(base.length) || 'index.html')) {
    issues.add('站点地图地址无效：' + location)
  }
}

// 同时覆盖 Vue 首页、侧栏、文章锚点和静态资源。根路径以外的站内 URL 在 Pages 下会失效。
let checked = 0
for (const [name, html] of contents) {
  for (const [, raw] of html.matchAll(/<(?:a|img|link|script)\b[^>]*?\s(?:href|src)="([^"]+)"/g)) {
    const url = new URL(raw, 'https://docs.invalid' + base + name)
    if (url.origin !== 'https://docs.invalid') continue
    const path = decodeURIComponent(url.pathname.slice(base.length)) || 'index.html'
    const id = decodeURIComponent(url.hash.slice(1))
    const target = contents.get(path)
    if (!url.pathname.startsWith(base) || !existsSync(join(out, path)) ||
      (id && target && !target.includes('id="' + id + '"'))) issues.add(name + ' → ' + raw)
    checked++
  }
}
if (issues.size) throw Error([...issues].join('\n'))
console.log('文档检查通过：', pages.length, '页，', checked, '处链接和资源引用。')
