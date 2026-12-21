# vitepress-theme-tdesign

可独立使用的 VitePress 1.x 主题，包含 TDesign 组件、浅色和深色样式、中文本地搜索和按任务组织的文档首页。协议见 [LICENSE](LICENSE)。目前通过本地包引用，不依赖公共 npm 同名包。

## 接入

复制本目录到文档项目的 `vitepress-theme-tdesign/`，在文档项目目录运行：

```bash
npm install vitepress@1.6.4 vue@^3.5 tdesign-vue-next@^1.21.1 tdesign-icons-vue-next@^0.4.12 ./vitepress-theme-tdesign
```

在 `.vitepress/theme/index.js` 中导出：

```js
export { default } from 'vitepress-theme-tdesign'
```

在 `.vitepress/config.mjs` 中配置项目自己的标题、导航和侧栏，并添加：

```js
import { localSearch } from 'vitepress-theme-tdesign/search'

export default {
  vite: { ssr: { noExternal: [/^tdesign-/, 'vitepress-theme-tdesign'] } },
  themeConfig: { search: localSearch }
}
```

## 首页

在 `index.md` 中填写标题、说明、按钮和栏目。站内链接以斜杠开头，不含站点 base。图标可选 server、layers、desktop、swap、link、code，默认是书本。

```md
---
layout: page
sidebar: false
aside: false
landing:
  title: 项目文档
  description: 了解项目，完成第一次安装。
  actions:
    - { text: 开始使用, link: /guide }
  heading: 常用指南
  groups:
    - title: 入门
      icon: server
      links:
        - [安装, /guide]
---
<DocsHome />
```

新增 `guide.md` 即可预览。常规文档沿用 VitePress 侧栏、右侧目录与上下篇导航。
