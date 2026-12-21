# 维护文档与复用主题

[OpenQZ Wiki](https://danvei233.github.io/OPENQZ/) 由仓库里的 Markdown 生成。修改教程请编辑 `docs/` 下的对应文件。镜像注入工具直接将 `templates.md` 用作包内说明，接管工具使用 `adoption.md`。这两页请保持纯 Markdown，并保留命令需要的参数。

## 在本地预览

使用 Node.js 24，在仓库根目录执行：

```bash
cd docs
npm ci
npm run dev
```

按终端打印的地址打开预览。提交前运行 `npm run build`，生成静态文件并检查链接。运行 `npm run preview` 可按部署时的 `/OPENQZ/` 路径检查成品。

## 新增或修改文章

1. 在 `docs/` 根目录编写 Markdown，首行用一级标题。开头说清适用条件，把无法撤销的动作放在命令前说明。
2. 新文章要在 `.vitepress/catalog.mjs` 登记标题和文件名（不含 `.md`）。这里也控制侧栏顺序。首页常用入口在 `index.md` 的 `landing` 中配置。
3. 正文链接使用相对路径，例如 `[制作模板](templates.md)`。截图放在 `images/`，添加替代文字。发布前检查截图、示例地址、日志和凭据。
4. 若主控离线手册也要带上这页，在 `Deploy/master/build.py` 增加文章和用到的图片。

## GitHub Pages 发布

主分支更新文档时，[文档工作流](https://github.com/danvei233/OPENQZ/actions/workflows/docs.yml)会安装锁定版本的依赖、构建、检查并部署。拉取请求只做构建验证。发布与安装包构建互相独立。工作流只将检查通过的静态文件同步到 `gh-pages` 分支，再请求 GitHub Pages 发布。不要在该分支手工修改页面。

自己部署时，先准备专门存放静态文件的 `gh-pages` 分支，在 **Settings → Pages** 选择 **Deploy from a branch → gh-pages → / (root)**。按仓库路径修改 `base`、站点地图域名和项目链接。在 Actions 中手动运行一次 Documentation。发布目录为 `docs/.vitepress/dist`。

## 在其他项目里使用同一套主题

`docs/vitepress-theme-tdesign` 是独立的本地包。它继承 VitePress 默认布局，使用 TDesign Vue Next 的按钮和 TDesign Icons，统一导航、首页、文章、明暗主题和中文本地搜索。项目名称、图标、导航与内容由使用它的站点提供。

把包目录复制到另一个 VitePress 项目，参考[主题使用说明](https://github.com/danvei233/OPENQZ/tree/main/docs/vitepress-theme-tdesign)安装依赖并导出主题。普通文章只需写 Markdown。
