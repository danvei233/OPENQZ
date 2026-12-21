import { defineConfig } from 'vitepress'
import { copyFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { base, pages, sections } from './catalog.mjs'
import { localSearch } from 'vitepress-theme-tdesign/search'

const repo = 'https://github.com/danvei233/OPENQZ'
const files = new Set(pages.map(slug => slug + '.md'))

export default defineConfig({
  lang: 'zh-CN',
  title: 'OpenQZ 文档',
  description: '从安装主控、接入宿主机，到开通云主机、迁移轻舟业务和接入小黑财务。',
  base,
  buildEnd({ outDir }) {
    copyFileSync(new URL('../../LICENSE', import.meta.url), join(outDir, 'LICENSE'))
  },
  srcExclude: ['*/**', ...readdirSync(new URL('../', import.meta.url))
    .filter(name => name.endsWith('.md') && !files.has(name))],
  head: [['link', { rel: 'icon', href: base + 'openqz.svg' }]],
  sitemap: {
    hostname: 'https://danvei233.github.io',
    transformItems: items => items.map(item => ({ ...item, url: base + item.url.replace(/^\//, '') }))
  },
  vite: { ssr: { noExternal: [/^tdesign-/, 'vitepress-theme-tdesign'] } },
  themeConfig: {
    logo: '/openqz.svg',
    nav: [
      { text: '使用指南', link: '/overview' },
      { text: '迁移与对接', link: '/migration' },
      { text: '开发', link: '/development' },
      { text: '前端演示', link: 'https://danvei233.github.io/RemoteWebPlus/' }
    ],
    sidebar: sections.map(([text, items]) => ({
      text, items: items.map(([label, slug]) => ({ text: label, link: '/' + slug }))
    })),
    socialLinks: [{ icon: 'github', link: repo }],
    search: localSearch,
    editLink: { pattern: repo + '/edit/main/docs/:path', text: '在 GitHub 上编辑此页' },
    lastUpdated: { text: '最后更新' },
    docFooter: { prev: '上一篇', next: '下一篇' },
    outline: { level: [2, 3], label: '本页目录' },
    darkModeSwitchLabel: '外观', lightModeSwitchTitle: '切换到浅色', darkModeSwitchTitle: '切换到深色',
    sidebarMenuLabel: '目录', returnToTopLabel: '返回顶部', skipToContentLabel: '跳到正文',
    footer: { message: 'OpenQZ · <a href="' + repo + '/blob/main/LICENSE">MITNC-1.0</a>' },
    notFound: { title: '找不到这篇文档', quote: '试试搜索标题或关键词。', linkText: '返回文档首页' }
  }
})
