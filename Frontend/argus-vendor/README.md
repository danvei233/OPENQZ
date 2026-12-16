# Argus 宿主机任务管理器

`website/src/components/replica` 来自用户提供的 Argus-main.zip（Ray-lea/Argus）。上游许可证见 LICENSE。`layout.tsx` 复用原版导航、概况卡、性能标题与统计布局；`plugin.tsx` 连接本机控制器的分页查询与进程操作。演示机和宿主机的指标集不同，页面仅列出控制器实际采集的读数。

在 Frontend/argus-vendor 执行 `npm ci`，在 Frontend/portal 执行 `npm ci`、`npm run build:host-tasks`。输出 Controller/internal/hypervpanel/argus.mjs 包含组件、React、CSS、Logo 和上游 SVG 曲线绘图代码；接着使用 Go 构建控制器。插件运行时只需加载该静态入口与调用 taskData。
