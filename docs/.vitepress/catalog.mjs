// 侧栏与发布清单共用一份目录。研发笔记和本地验收材料不进站点。
export const sections = [
  ['开始使用', [
    ['平台与功能', 'overview'],
    ['下载与安装主控', 'getting-started'],
    ['接入 PVE 和 Hyper-V', 'controller-install'],
    ['制作镜像与填写 meta', 'templates'],
    ['开通第一台云主机', 'instances']
  ]],
  ['被控与宿主机', [
    ['PVE 被控设置', 'pve-settings'],
    ['Hyper-V 被控设置', 'hyperv-settings'],
    ['被控控制台图解', 'controller-tour']
  ]],
  ['日常操作', [
    ['客户面板与命令行', 'console'],
    ['远程连接与排查', 'remote-access'],
    ['主控与被控更新、回滚', 'system-update'],
    ['维护、升级与到期策略', 'operations']
  ]],
  ['迁移与财务', [
    ['选择迁移路线', 'migration'],
    ['导入轻舟数据库', 'legacy-import'],
    ['逐台接管已有实例', 'adoption'],
    ['对接小黑财务', 'lightboat'],
    ['轻舟行为差异核对', 'lightboat-compat-audit'],
    ['异步任务接口', 'lightboat-async']
  ]],
  ['开发者指南', [
    ['源码结构与本地开发', 'development'],
    ['构建与发布', 'release'],
    ['维护文档与复用主题', 'documentation'],
    ['第三方许可', 'THIRD_PARTY_NOTICES']
  ]]
]
export const pages = ['index', ...sections.flatMap(([, items]) => items.map(([, slug]) => slug))]
export const base = '/OPENQZ/'
