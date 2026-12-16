<template>
  <section class="remote-page">
    <header class="identity">
      <div class="os-icon"><component :is="osIcon" /></div>
      <div class="identity-text">
        <h1>辅助远程</h1>
        <div class="machine"><strong>{{ host.name }}</strong><span>{{ host.osName || host.osType }}</span></div>
      </div>
      <span class="status" :class="remoteStatusTone">{{ remoteStatusText }}</span>
    </header>
    <div class="panels">
      <section class="panel">
        <h2>连接方式</h2>
        <RemoteMethods :page="page" />
      </section>
      <section class="panel credentials">
        <h2>登录信息</h2>
        <div class="details">
          <div v-for="field in [{ label: '远程地址', value: remoteAddress }, { label: '系统用户', value: remoteUser }]" :key="field.label" class="field">
            <span>{{ field.label }}</span>
            <code>{{ field.value }}</code>
            <a-button type="text" :aria-label="`复制${field.label}`" :disabled="field.value === '-'" @click="copyText(field.value, field.label)"><CopyOutlined /></a-button>
          </div>
          <div v-if="canWrite" class="field">
            <span>系统密码</span>
            <code>{{ showPassword ? systemPassword : maskedPassword }}</code>
            <a-button type="text" :aria-label="showPassword ? '隐藏密码' : '显示密码'" @click="toggleSystemPassword">
              <component :is="showPassword ? EyeInvisibleOutlined : EyeOutlined" />
            </a-button>
            <a-button type="text" aria-label="复制系统密码" @click="copySystemPassword"><CopyOutlined /></a-button>
          </div>
        </div>
      </section>
    </div>
    <section v-if="tools.length" class="panel tools">
      <h2>第三方远程</h2>
      <details v-for="tool in tools" :key="tool.key">
        <summary><img v-if="logos[tool.key]" :src="logos[tool.key]" alt="" />{{ tool.name }}{{ tool.enabled === false ? '（暂不可用）' : '' }}</summary>
        <p>{{ tool.description }}</p>
        <template v-if="tool.enabled !== false">
          <div v-if="tool.id" class="field"><span>识别码</span><code>{{ tool.id }}</code><a-button type="text" aria-label="复制识别码" @click="copyText(tool.id, '识别码')"><CopyOutlined /></a-button></div>
          <div v-if="tool.code" class="field">
            <span>验证码</span><code>{{ visibleCodes[tool.key] ? tool.code : maskCode(tool.code) }}</code>
            <a-button type="text" aria-label="显示或隐藏验证码" @click="toggleCode(tool.key)"><component :is="visibleCodes[tool.key] ? EyeInvisibleOutlined : EyeOutlined" /></a-button>
            <a-button type="text" aria-label="复制验证码" @click="copyText(tool.code, '验证码')"><CopyOutlined /></a-button>
          </div>
          <a v-if="tool.downloadUrl" :href="tool.downloadUrl" target="_blank" rel="noopener noreferrer"><DownloadOutlined /> 下载客户端</a>
        </template>
      </details>
    </section>
  </section>
</template>

<script setup>
import { CopyOutlined, DesktopOutlined, EyeInvisibleOutlined, EyeOutlined, DownloadOutlined } from '@ant-design/icons-vue';
import { message } from 'ant-design-vue';
import { computed, h, reactive, ref, watch } from 'vue';
import RemoteMethods from '@/components/RemoteMethods.vue';
import { useDashboardStore } from '@/stores/dashboard';
import { useConsoleContext } from '@/composables/useConsoleContext';
import { getRemoteUser } from '@/utils/remoteAccess';
import almalinuxIconSvg from 'simple-icons/icons/almalinux.svg?raw';
import archlinuxIconSvg from 'simple-icons/icons/archlinux.svg?raw';
import centosIconSvg from 'simple-icons/icons/centos.svg?raw';
import debianIconSvg from 'simple-icons/icons/debian.svg?raw';
import fedoraIconSvg from 'simple-icons/icons/fedora.svg?raw';
import linuxIconSvg from 'simple-icons/icons/linux.svg?raw';
import rockylinuxIconSvg from 'simple-icons/icons/rockylinux.svg?raw';
import ubuntuIconSvg from 'simple-icons/icons/ubuntu.svg?raw';
import sunloginLogo from '@/assets/remote-logos/sunlogin.ico';
import todeskLogo from '@/assets/remote-logos/todesk.ico';
import myrtilleLogo from '@/assets/remote-logos/myrtille.ico';
import uuLogo from '@/assets/remote-logos/uu.ico';

const props = defineProps({ page: { type: Object, default: () => ({}) } });
const store = useDashboardStore();
const { canWrite } = useConsoleContext();
const showPassword = ref(false);
const revealedPassword = ref('');
const visibleCodes = reactive({});
const tools = computed(() => canWrite.value ? props.page.otherMethods || [] : []);
const logos = { sunlogin: sunloginLogo, todesk: todeskLogo, myrtille: myrtilleLogo, mytrille: myrtilleLogo, uu: uuLogo };

function extractSimpleIcon(svgRaw) {
  return {
    title: svgRaw.match(/<title>(.*?)<\/title>/)?.[1] || 'Linux',
    path: svgRaw.match(/<path d="([^"]+)"/)?.[1] || '',
  };
}

function createSimpleIconComponent(svgRaw) {
  const icon = extractSimpleIcon(svgRaw);
  return (_props, { attrs }) => h(
    'svg',
    {
      ...attrs,
      viewBox: '0 0 24 24',
      width: '1em',
      height: '1em',
      fill: 'currentColor',
      role: 'img',
      'aria-label': icon.title,
    },
    [
      h('title', icon.title),
      h('path', { d: icon.path }),
    ],
  );
}

const UbuntuIcon = createSimpleIconComponent(ubuntuIconSvg);
const DebianIcon = createSimpleIconComponent(debianIconSvg);
const CentosIcon = createSimpleIconComponent(centosIconSvg);
const LinuxIcon = createSimpleIconComponent(linuxIconSvg);
const FedoraIcon = createSimpleIconComponent(fedoraIconSvg);
const ArchlinuxIcon = createSimpleIconComponent(archlinuxIconSvg);
const RockylinuxIcon = createSimpleIconComponent(rockylinuxIconSvg);
const AlmalinuxIcon = createSimpleIconComponent(almalinuxIconSvg);
const FlatWindowsIcon = (_props, { attrs }) => h(
  'svg',
  {
    ...attrs,
    viewBox: '0 0 24 24',
    width: '1em',
    height: '1em',
    fill: 'currentColor',
    role: 'img',
    'aria-label': 'Windows',
  },
  [
    h('rect', { x: 3, y: 4, width: 8, height: 7, rx: 0.9 }),
    h('rect', { x: 13, y: 4, width: 8, height: 7, rx: 0.9 }),
    h('rect', { x: 3, y: 13, width: 8, height: 7, rx: 0.9 }),
    h('rect', { x: 13, y: 13, width: 8, height: 7, rx: 0.9 }),
  ],
);

const host = computed(() => store.host || {});
const osIcon = computed(() => resolveSystemIcon(host.value.osName));
const remoteAddress = computed(() => host.value.remoteAddress || '-');
const remoteUser = computed(() => getRemoteUser(host.value));
const systemPassword = computed(() => revealedPassword.value || '-');
const maskedPassword = computed(() => canWrite.value && store.hasCredentialsApi ? '••••••••' : maskCode(host.value.systemPassword));
watch([() => host.value.id, canWrite], () => {
  showPassword.value = false;
  revealedPassword.value = '';
  for (const key of Object.keys(visibleCodes)) delete visibleCodes[key];
});
function resolveSystemFamilyType(value) {
  const text = String(value || '').toLowerCase();
  if (text.includes('windows') || /\bwin/.test(text)) return 'windows';
  if (text.includes('ubuntu')) return 'ubuntu';
  if (text.includes('debian')) return 'debian';
  if (text.includes('centos')) return 'centos';
  if (text.includes('fedora')) return 'fedora';
  if (text.includes('arch')) return 'arch';
  if (text.includes('rocky')) return 'rocky';
  if (text.includes('alma')) return 'alma';
  if (text.includes('linux')) return 'linux';
  return 'generic';
}

function resolveSystemIcon(value) {
  const familyType = resolveSystemFamilyType(value);
  if (familyType === 'windows') return FlatWindowsIcon;
  if (familyType === 'ubuntu') return UbuntuIcon;
  if (familyType === 'debian') return DebianIcon;
  if (familyType === 'centos') return CentosIcon;
  if (familyType === 'fedora') return FedoraIcon;
  if (familyType === 'arch') return ArchlinuxIcon;
  if (familyType === 'rocky') return RockylinuxIcon;
  if (familyType === 'alma') return AlmalinuxIcon;
  if (familyType === 'linux') return LinuxIcon;
  return DesktopOutlined;
}

const remoteStatusText = computed(() => {
  const status = String(host.value.status || '').trim();
  return status || '状态未知';
});
const remoteStatusTone = computed(() => {
  const status = remoteStatusText.value;
  if (
    status.includes('开机')
    || status.includes('启动')
    || status.includes('关机中')
    || status.includes('重启')
    || status.includes('重装')
    || status.includes('处理中')
    || status.includes('等待')
  ) {
    return 'warning';
  }
  if (status.includes('运行')) return 'success';
  if (status.includes('关闭') || status.includes('关机')) return 'danger';
  return 'neutral';
});

function maskCode(value) {
  const text = String(value || '');
  return text ? '•'.repeat(Math.max(8, text.length)) : '-';
}

function toggleCode(key) {
  visibleCodes[key] = !visibleCodes[key];
}

async function copyText(value, label) {
  const text = String(value || '');
  if (!text || text === '-') {
    message.warning(`暂无可复制的${label}`);
    return;
  }

  try {
    await navigator.clipboard.writeText(text);
    message.success(`已复制${label}`);
  } catch {
    const input = document.createElement('input');
    input.value = text;
    document.body.appendChild(input);
    input.select();
    document.execCommand('copy');
    document.body.removeChild(input);
    message.success(`已复制${label}`);
  }
}

async function withSystemPassword(action) {
  if (!canWrite.value) return;
  try {
    const { systemPassword } = await store.getCredentials();
    if (canWrite.value) await action(systemPassword || '');
  } catch (error) {
    message.error(error?.message || '读取系统密码失败');
  }
}

function toggleSystemPassword() {
  if (showPassword.value) {
    revealedPassword.value = '';
    showPassword.value = false;
    return;
  }
  return withSystemPassword((password) => {
    revealedPassword.value = password;
    showPassword.value = true;
  });
}

function copySystemPassword() {
  return withSystemPassword((password) => copyText(password, '系统密码'));
}

</script>
<style scoped>
.remote-page {
  container: access / inline-size;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
  margin: 8px;
  color: var(--mmui-card-title);
}
.identity, .panel {
  min-width: 0;
  background: var(--mmui-card-surface-elevated);
  box-shadow: var(--mmui-card-shadow);
  border-radius: 14px;
  padding: 22px 24px 6px;
}
.identity {
  position: relative;
  overflow: hidden;
  display: grid;
  align-items: center;
  grid-template-columns: auto minmax(0, 1fr) auto;
  gap: 16px;
  padding-block: 24px;
  background: linear-gradient(110deg, rgba(var(--mmui-accent-blue-rgb), .12), transparent 65%), var(--mmui-card-surface-elevated);
}
.os-icon {
  display: grid;
  place-items: center;
  width: 54px;
  height: 54px;
  font-size: 30px;
  border-radius: 16px;
  color: white;
  background: linear-gradient(135deg, #6687ff, #384bd6);
  box-shadow: 0 6px 16px rgba(59, 87, 214, .18);
}
h1, h2 { color: inherit; margin: 0; font-weight: 650; }
h1 { font-size: 22px; line-height: 1.35; }
h2 { font-size: 17px; line-height: 26px; padding-bottom: 12px; border-bottom: 1px solid var(--mmui-shell-border); }
.machine { display: flex; align-items: baseline; flex-wrap: wrap; gap: 2px 12px; font-size: 14px; margin-top: 4px; overflow-wrap: anywhere; }
.machine span, .field > span, details p { color: var(--mmui-text-soft); }
.status { display: flex; align-items: center; gap: 7px; font-size: 13px; font-weight: 500; }
.status::before { content: ''; width: 8px; height: 8px; background: currentColor; border-radius: 50%; }
.status.success::before { background: #16b67d; box-shadow: 0 0 0 4px #16b67d1a; }
.status.warning::before { background: #eda62c; }
.status.danger::before { background: #da5555; }
.panels { display: grid; grid-template-columns: minmax(0, 1.45fr) minmax(340px, 1fr); gap: 12px; }
.credentials, .details { display: flex; flex-direction: column; }
.details { flex: 1; }
.field { display: flex; align-items: center; flex: 1; padding-block: 10px; min-width: 0; }
.field + .field { border-top: 1px solid var(--mmui-shell-border); }
.field > span { flex: none; font-size: 13px; margin-right: 16px; }
.field code { flex: 1; min-width: 0; font: 500 14px/1.6 Consolas, monospace; overflow-wrap: anywhere; white-space: pre-wrap; user-select: all; }
.field .ant-btn { flex: none; display: grid; place-items: center; width: 40px; height: 44px; padding: 0; color: var(--mmui-text-soft); font-size: 16px; }
.field .ant-btn:last-child { margin-right: -8px; }
.field .ant-btn:hover { color: var(--mmui-accent-blue); }
details { padding: 14px 0; }
summary { cursor: pointer; font-weight: 600; }
summary img { height: 24px; margin-right: 8px; }
@container access (max-width: 870px) {
  .panels { grid-template-columns: minmax(0, 1fr); }
  .panel { padding: 18px 18px 4px; }
  .field { padding-block: 6px; }
}
@container access (max-width: 490px) {
  .panel { padding: 14px 14px 3px; }
  .identity { gap: 12px; padding: 16px 14px; }
  .os-icon { width: 40px; height: 40px; font-size: 24px; border-radius: 12px; }
  h1 { font-size: 18px; }
  h2 { font-size: 16px; padding-bottom: 10px; }
  .machine { font-size: 12px; }
  .field > span { margin-right: 10px; }
  .field code { font-size: 13px; }
}
</style>
