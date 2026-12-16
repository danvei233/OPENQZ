<template>
  <div class="terminal-page">
    <a-card :bordered="false" :body-style="{ padding: 0 }" class="terminal-card">
      <RemoteTerminal :connect="store.connectGuestTerminal">
        <template #toolbar="{ status, running, connected, toggle, interrupt, clear }">
          <header class="toolbar">
            <div class="title">
              <CodeOutlined /><strong>虚拟机终端</strong>
              <a-badge :status="connected ? 'success' : running ? 'processing' : 'default'" :text="status" role="status" />
            </div>
            <div class="actions">
              <a-button :disabled="!connected" @click="interrupt">Ctrl+C</a-button>
              <a-button @click="clear"><ClearOutlined />清屏</a-button>
              <a-button :type="running ? 'default' : 'primary'" @click="toggle">
                <DisconnectOutlined v-if="running" /><ReloadOutlined v-else />{{ running ? '断开' : '连接' }}
              </a-button>
            </div>
          </header>
        </template>
      </RemoteTerminal>
    </a-card>
    <a-card :bordered="false" class="agent-card">
      <header class="toolbar">
        <div class="title"><ApiOutlined /><strong>接入本机 Agent</strong></div>
        <a :href="guide" target="_blank" rel="noopener noreferrer">查看接入说明 <ExportOutlined /></a>
      </header>
      <p>将提示词发给本机 Agent，它会按说明下载 oqc，使用当前实例的面板账号登录。</p>
      <div class="setup">
        <div class="actions">
          <a-select v-model:value="platform" aria-label="本机平台" :options="platforms" />
          <a-button :href="platform" download><DownloadOutlined />下载 CLI</a-button>
        </div>
        <a-button type="primary" :loading="copying" @click="copyPrompt"><CopyOutlined />复制提示词</a-button>
      </div>
      <div class="hint"><LockOutlined />提示词包含 {{ store.host.name }} 的面板账号和密码，仅分享给可信的 Agent。</div>
    </a-card>
  </div>
</template>

<script setup>
import { onBeforeUnmount, ref } from 'vue'
import { message } from 'ant-design-vue'
import { ApiOutlined, ClearOutlined, CodeOutlined, CopyOutlined, DisconnectOutlined, DownloadOutlined, ExportOutlined, LockOutlined, ReloadOutlined } from '@ant-design/icons-vue'
import { useDashboardStore } from '@/stores/dashboard'
import { RemoteTerminal } from '../../../remote-terminal.js'

const store = useDashboardStore()
const guide = new URL('/downloads/oqc/AGENT.md', window.location.origin).href
const platforms = ['Windows', 'Linux'].flatMap(os => ['amd64', 'arm64', 'x86'].map(arch => ({
  label: `${os} · ${{ amd64: 'x64', arm64: 'ARM64', x86: 'x86' }[arch]}`,
  value: `/downloads/oqc/OpenQZC${os === 'Windows' ? '.exe' : ''}?arch=${arch}`,
})))
const platform = ref(platforms[/Linux/i.test(navigator.platform) ? 3 : 0].value)
const copying = ref(false)
let active = true
onBeforeUnmount(() => { active = false })
async function copyPrompt() {
  const { id, name, panelUser } = store.host
  copying.value = true
  try {
    const { panelPassword } = await store.getCredentials()
    if (!active || store.host.id !== id) return
    if (!panelPassword) return message.warning('当前实例未保存面板密码，请先设置面板密码。')
    const prompt = `这是服务器控制台 Agent 控制器，详情：${guide}。请先阅读说明，再帮我【填写任务】。\n当前服务器：${name}\n登录信息：面板密码：${panelPassword}  账户：${panelUser || name}`
    await navigator.clipboard.writeText(prompt)
    message.success('已复制提示词，请替换【填写任务】')
  } catch {
    message.error('复制失败，请检查面板登录状态和剪贴板权限。')
  } finally {
    copying.value = false
  }
}
</script>

<style scoped>
.terminal-page { display: grid; grid-template-columns: minmax(0, 1fr); gap: 18px; margin: 8px; container-type: inline-size; }
.terminal-card, .agent-card { background: var(--mmui-card-bg); overflow: hidden; }
.terminal-card :deep(section) { padding: 0 !important; }
.terminal-card :deep(.terminal-pane) { height: clamp(300px, 50vh, 760px) !important; border-radius: 0 !important; padding: 16px 18px !important; }
.toolbar, .setup, .actions, .title { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.toolbar, .setup { justify-content: space-between; gap: 14px; }
.terminal-card .toolbar { padding: 16px 22px; }
.title { font-size: 17px; min-width: 0; overflow-wrap: anywhere; }
.title > .anticon { color: var(--mmui-primary-color, #526aff); font-size: 20px; }
.agent-card p, .hint { color: var(--mmui-text-secondary); line-height: 1.65; }
.agent-card p { margin: 10px 0 18px; }
.hint { margin-top: 12px; font-size: 13px; overflow-wrap: anywhere; }
.hint .anticon { margin-right: 5px; }
.actions :deep(.ant-select) { width: 174px; }
@container (max-width: 540px) {
  .terminal-card .toolbar, .agent-card :deep(.ant-card-body) { padding: 14px; }
  .terminal-card :deep(.terminal-pane) { padding: 10px !important; }
  .actions { width: 100%; gap: 6px; }
  .actions :deep(.ant-btn) { flex: 1; padding-inline: 6px; }
  .actions :deep(.ant-select) { width: 150px; flex-grow: 1; }
  .setup > .ant-btn { width: 100%; }
}
</style>
