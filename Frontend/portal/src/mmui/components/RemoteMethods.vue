<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { CloudServerOutlined, CodeOutlined, DesktopOutlined, GlobalOutlined } from '@ant-design/icons-vue';
import remoteConsoleGraphic from '@/assets/iconly-glass/console.svg';
import remoteFileGraphic from '@/assets/iconly-glass/file.svg';
import remoteNetworkGraphic from '@/assets/iconly-glass/network.svg';
import { useDashboardStore } from '@/stores/dashboard';
import { useConsoleContext } from '@/composables/useConsoleContext';
import { useRemoteConnection } from '@/composables/useRemoteConnection';
import { normalizeRemoteLoginMethod } from '@/utils/remoteAccess';

const props = defineProps({ page: Object, overview: Boolean });
const store = useDashboardStore();
const { canWrite } = useConsoleContext();
const { isActionLoading, openVncConsole, downloadRdpLoginScript } = useRemoteConnection();
const icons = { web: GlobalOutlined, vnc: CloudServerOutlined, rdp: DesktopOutlined, ssh: CodeOutlined };
const homeIcons = { web: remoteNetworkGraphic, vnc: remoteConsoleGraphic, rdp: remoteFileGraphic, ssh: remoteNetworkGraphic };
const narrow = window.matchMedia('(max-width: 768px)');
const mobile = ref(narrow.matches);
function updateWidth() { mobile.value = narrow.matches; }
onMounted(() => narrow.addEventListener('change', updateWidth));
onBeforeUnmount(() => narrow.removeEventListener('change', updateWidth));

const methods = computed(() => {
  const items = props.page?.primaryMethods || [];
  const result = items.map(raw => {
    const item = normalizeRemoteLoginMethod(raw, store.host, mobile.value);
    const local = item.key === 'rdp' || item.key === 'ssh';
    const kind = local ? 'local' : item.key === 'web' ? 'desktop' : 'console';
    const enabled = item.enabled !== false && (!local || !!store.host.remoteAddress);
    const description = !enabled ? (local ? '暂未分配远程地址' : '当前节点暂未提供此方式')
      : item.key === 'vnc' ? '查看启动画面，排查系统故障'
      : item.key === 'web' ? (item.name.includes('SSH') ? '在浏览器中打开终端' : '在浏览器中打开远程桌面')
      : item.description;
    return { ...item, kind, enabled, description };
  });
  const web = result.find(item => item.key === 'web' && item.enabled);
  const preferred = web || result.find(item => item.enabled && item.primary) || result.find(item => item.enabled);
  return [...(preferred ? [preferred] : []), ...result.filter(item => item !== preferred)]
    .map(item => ({ ...item, primary: item === preferred }));
});
function connect(item) {
  if (!item.enabled || !canWrite.value) return;
  if (item.kind === 'local') return downloadRdpLoginScript();
  if (item.key === 'vnc' || item.key === 'web') return openVncConsole(item.kind);
  const link = props.page?.links?.[item.key];
  if (link) window.open(link, '_blank', 'noopener');
}
</script>

<template>
  <div class="remote-methods" :class="{ 'is-overview': overview }">
    <p v-if="!canWrite || !methods.length" class="empty">{{ canWrite ? '暂无可用的远程方式' : '当前账号仅可查看实例信息' }}</p>
    <div v-else class="methods" :style="{ '--count': methods.length }">
      <article v-for="item in methods" :key="item.key" class="method" :class="[item.key, { unavailable: !item.enabled }]">
        <img v-if="overview" class="home-icon" :src="homeIcons[item.key] || remoteConsoleGraphic" alt="" />
        <span v-else class="symbol" aria-hidden="true"><component :is="icons[item.key] || DesktopOutlined" /></span>
        <div class="copy">
          <strong>{{ item.name }}</strong>
          <p>{{ item.description }}</p>
        </div>
        <a-button :type="item.primary ? 'primary' : 'default'" :disabled="!item.enabled" :loading="isActionLoading(item.kind)"
          :aria-label="`${item.name} · ${item.enabled ? item.actionLabel : '暂不可用'}`" @click="connect(item)">
          {{ item.enabled ? item.actionLabel : '暂不可用' }}
        </a-button>
      </article>
    </div>
  </div>
</template>

<style scoped>
.remote-methods { container: methods / inline-size; min-width: 0; flex: 1; display: flex; flex-direction: column; }
.methods { display: grid; flex: 1; align-content: stretch; }
.method {
  display: grid; grid-template-columns: auto minmax(0, 1fr) auto; gap: 14px;
  align-items: center; padding: 19px 0; min-width: 0; --tone: var(--mmui-accent-blue);
}
.method + .method { border-top: 1px solid var(--mmui-shell-border); }
.method.vnc { --tone: #9562ec; }
.method.rdp, .method.ssh { --tone: #0baf90; }
.method.unavailable { --tone: var(--mmui-text-soft); }
.home-icon {
  display: block; width: 34px; height: 34px; object-fit: contain;
  filter: drop-shadow(0 8px 14px rgba(var(--mmui-accent-blue-rgb), .16));
}
.rdp .home-icon, .ssh .home-icon { filter: drop-shadow(0 8px 14px rgba(37, 211, 145, .16)); }
.vnc .home-icon { filter: drop-shadow(0 8px 14px rgba(143, 99, 255, .16)); }
.symbol {
  display: grid; place-items: center; width: 44px; height: 44px; border-radius: 13px;
  font-size: 22px; color: var(--tone); background: color-mix(in srgb, var(--tone) 11%, transparent);
}
.copy { min-width: 0; overflow-wrap: anywhere; }
strong { color: var(--mmui-card-title); font-size: 15px; line-height: 1.4; font-weight: 600; }
p { margin: 4px 0 0; color: var(--mmui-text-soft); font-size: 13px; line-height: 1.55; }
.empty { padding: 18px 0; }
.method .ant-btn { min-width: 108px; min-height: 42px; padding-inline: 14px; font-size: 14px; border-radius: 9px; }
@container methods (max-width: 435px) {
  .method { gap: 10px; padding: 15px 0; }
  .symbol { width: 36px; height: 36px; font-size: 19px; border-radius: 11px; }
  .method .ant-btn { min-width: 88px; padding-inline: 10px; font-size: 13px; min-height: 44px; }
  strong { font-size: 14px; }
  p { font-size: 12px; }
}
@container methods (max-width: 294px) {
  .remote-methods:not(.is-overview) .method { grid-template-columns: minmax(0, 1fr) auto; }
  .symbol { display: none; }
}
@container methods (min-width: 620px) {
  .is-overview .methods { grid-template-columns: repeat(var(--count), minmax(0, 1fr)); padding-block: 12px 22px; }
  .is-overview .method { grid-template-columns: 1fr; grid-template-rows: auto 1fr auto; align-items: start; gap: 12px; padding: 0 clamp(14px, 2.4cqi, 30px); }
  .is-overview .method + .method { border-top: 0; border-left: 1px solid var(--mmui-shell-border); }
  .is-overview .method:first-child { padding-left: 0; }
  .is-overview .method:last-child { padding-right: 0; }
  .is-overview .method:only-child { grid-template-columns: auto 1fr auto; grid-template-rows: auto; align-items: center; }
}
</style>
