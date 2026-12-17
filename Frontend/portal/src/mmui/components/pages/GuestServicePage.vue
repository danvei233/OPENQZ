<template>
  <ConsolePage title="Guest 服务">
    <template #summary>
      <a-badge :status="stateColor" :text="stateLabel" />
      <a-button type="text" shape="circle" aria-label="刷新 Guest 服务" :loading="loading" @click="refresh"><ReloadOutlined /></a-button>
    </template>
    <a-card :bordered="false">
      <template #title><img :src="infoIcon" alt="" />服务状态</template>
      <a-alert v-if="error" type="error" show-icon :message="error" class="guest-service__error" />
      <a-spin :spinning="loading && !status">
        <a-descriptions :column="{ xs: 1, sm: 2, xxl: 3 }">
          <a-descriptions-item label="云主机">{{ store.host.name }}</a-descriptions-item>
          <a-descriptions-item label="控制器管理版本">{{ store.host.controllerVersion || '青州' }}</a-descriptions-item>
          <a-descriptions-item label="连接代数">{{ status?.generation ?? '—' }}</a-descriptions-item>
          <a-descriptions-item label="最近在线">{{ formatTime(status?.lastSeenAt) }}</a-descriptions-item>
          <a-descriptions-item label="采样时间">{{ formatTime(status?.observedAt) }}</a-descriptions-item>
          <a-descriptions-item v-if="status?.reasonCode" label="状态详情">{{ reasonLabel }}</a-descriptions-item>
        </a-descriptions>
      </a-spin>
    </a-card>
    <a-card :bordered="false">
      <template #title><img :src="settingsIcon" alt="" />环境信息</template>
      <a-spin :spinning="loading && !status">
        <a-descriptions :column="{ xs: 1, sm: 2, xxl: 3 }">
          <a-descriptions-item label="Agent 版本">{{ environment.agentVersion || '—' }}</a-descriptions-item>
          <a-descriptions-item label="协议版本">{{ environment.protocolVersion ?? '—' }}</a-descriptions-item>
          <a-descriptions-item label="通信方式">{{ environment.transport || '—' }}</a-descriptions-item>
          <a-descriptions-item label="操作系统">{{ systemName }}</a-descriptions-item>
          <a-descriptions-item label="架构">{{ environment.arch || '—' }}</a-descriptions-item>
          <a-descriptions-item label="主机名">{{ environment.hostname || '—' }}</a-descriptions-item>
          <a-descriptions-item label="执行权限">{{ environment.privilege || '—' }}</a-descriptions-item>
          <a-descriptions-item label="虚拟化平台">{{ environment.hypervisor || '—' }}</a-descriptions-item>
          <a-descriptions-item label="Shell">{{ (environment.shells || []).join(' · ') || '—' }}</a-descriptions-item>
          <a-descriptions-item label="可用能力">
            <a-space v-if="environment.capabilities?.length" wrap>
              <a-tag v-for="capability in environment.capabilities" :key="capability">{{ capability }}</a-tag>
            </a-space>
            <span v-else>—</span>
          </a-descriptions-item>
        </a-descriptions>
      </a-spin>
    </a-card>
    <a-card v-if="store.host.controllerVersion === '新的' && store.host.virtualType === 'hyperv'" :bordered="false">
      <template #title><img :src="diskIcon" alt="" />系统盘</template>
      <template #extra>
        <a-popconfirm v-if="canWrite" title="将系统分区扩展到最大可用空间？" ok-text="确认扩展" cancel-text="取消"
          :disabled="growing || status?.state !== 'online'" @confirm="growRoot">
          <a-button :disabled="status?.state !== 'online'" :loading="growing">扩展系统分区</a-button>
        </a-popconfirm>
      </template>
      <p class="guest-service__hint">系统盘扩容后，使用连续空闲空间扩展 Windows 系统卷或 Linux 根分区。LVM 会分配卷组中的全部空闲空间给根卷。请先备份重要数据。</p>
      <a-alert v-if="growthMessage" show-icon :type="growthFailed ? 'error' : 'success'" :message="growthMessage" />
    </a-card>
    <a-card v-if="failover?.supported" :bordered="false">
      <template #title><img :src="networkIcon" alt="" />网络灾备</template>
      <a-alert v-if="saveError || policyError" type="error" show-icon :message="saveError || policyError" class="guest-service__error" />
      <a-descriptions :column="{ xs: 1, sm: 2, xxl: 3 }">
        <a-descriptions-item label="转发状态">
          <a-tag :color="failover.policy?.active ? 'warning' : 'success'">{{ failover.policy?.active ? 'vsock 灾备' : '常规网络' }}</a-tag>
        </a-descriptions-item>
        <a-descriptions-item label="最近探测">{{ formatTime(failover.policy?.lastCheck) }}</a-descriptions-item>
        <a-descriptions-item label="连续采样">失败 {{ failover.policy?.failures || 0 }} / 恢复 {{ failover.policy?.successes || 0 }}</a-descriptions-item>
      </a-descriptions>
      <a-alert v-if="failover.policy?.lastError" type="warning" show-icon :message="failover.policy.lastError" class="guest-service__error" />
      <a-form layout="vertical" :disabled="!canWrite || saving">
        <a-form-item label="灾备策略">
          <a-radio-group v-model:value="draft.mode" @change="dirty = true">
            <a-radio-button value="auto">自动</a-radio-button>
            <a-radio-button value="manual">手动</a-radio-button>
            <a-radio-button value="disabled">关闭</a-radio-button>
          </a-radio-group>
        </a-form-item>
        <a-form-item label="灾备端口列表">
          <a-radio-group v-model:value="draft.ports" @change="dirty = true">
            <a-radio value="all">全部端口</a-radio>
            <a-radio value="remote">仅远程访问端口</a-radio>
          </a-radio-group>
        </a-form-item>
        <a-form-item v-if="draft.mode === 'auto'" label="连接探测目标（母机 / 网关 IP 或主机名）">
          <a-input v-model:value="draft.probeTarget" placeholder="例如 192.168.9.1" :maxlength="253" @change="dirty = true" />
        </a-form-item>
        <p class="guest-service__hint">Guest 在线期间每 5 秒探测一次，连续 3 次失败切入灾备，连续 3 次成功恢复。手动开关会保存为手动策略。关闭策略后保留当前转发状态。</p>
        <a-space v-if="canWrite" wrap>
          <a-button type="primary" :loading="saving" @click="savePolicy()">保存策略</a-button>
          <a-button :disabled="saving || status?.state !== 'online'" @click="savePolicy(true)">开启灾备</a-button>
          <a-button :disabled="saving || status?.state !== 'online'" @click="savePolicy(false)">关闭灾备</a-button>
        </a-space>
      </a-form>
    </a-card>
  </ConsolePage>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import ConsolePage from './ConsolePage.vue';
import infoIcon from '@/assets/iconly-glass/Info.svg';
import settingsIcon from '@/assets/iconly-glass/Setting.svg';
import diskIcon from '@/assets/iconly-glass/Disk.svg';
import networkIcon from '@/assets/iconly-glass/network.svg';
import { ReloadOutlined } from '@ant-design/icons-vue';
import { useDashboardStore } from '@/stores/dashboard';
import { useConsoleContext } from '../../composables/useConsoleContext';

const store = useDashboardStore();
const { canWrite } = useConsoleContext();
const failover = ref(null);
const policyError = ref('');
const saveError = ref('');
const saving = ref(false);
const dirty = ref(false);
const draft = ref({ mode: 'disabled', ports: 'all', probeTarget: '' });
const status = ref(null);
const error = ref('');
const loading = ref(false);
let timer;
let generation = 0;
let saveGeneration = 0;
let disposed = false;
const growing = ref(false);
const growthMessage = ref('');
const growthFailed = ref(false);
async function growRoot() {
  if (growing.value || !canWrite.value || status.value?.state !== 'online') return;
  const id = store.host.id;
  growing.value = true;
  growthMessage.value = '';
  try {
    const { beforeBytes, afterBytes } = await store.growGuestRoot();
    if (disposed || id !== store.host.id) return;
    if (!(beforeBytes > 0 && afterBytes >= beforeBytes)) throw new Error('请核对系统卷实际容量。');
    const format = bytes => `${(bytes / 1073741824).toFixed(2)} GiB`;
    growthFailed.value = false;
    growthMessage.value = afterBytes === beforeBytes
      ? `系统卷容量保持 ${format(afterBytes)}，请检查可用空间。`
      : `系统卷已扩展：${format(beforeBytes)} → ${format(afterBytes)}`;
  } catch (cause) {
    if (disposed || id !== store.host.id) return;
    growthFailed.value = true;
    growthMessage.value = cause?.message || '系统分区扩展失败';
  } finally {
    if (id === store.host.id) growing.value = false;
  }
}

const environment = computed(() => status.value?.environment || {});
const stateLabel = computed(() => ({
  online: '已连接', offline: '已断开', connecting: '连接中',
  not_configured: '未接入', incompatible: '版本不兼容',
  trust_failed: '来源验证失败', updating: '更新中',
}[status.value?.state] || (status.value?.state || '待获取')));
const stateColor = computed(() => ({
  online: 'success', offline: 'error', connecting: 'processing',
  trust_failed: 'error', incompatible: 'warning', updating: 'processing',
}[status.value?.state] || 'default'));
const reasonLabel = computed(() => ({
  legacy_controller: '青州控制器',
  guest_service_unavailable: '宿主机 Guest 服务待接入',
  waiting_for_guest: '等待云主机内的来宾服务连接',
  host_stopped: '宿主机服务已停止',
  authentication_failed: '来宾身份验证失败，请检查证书与实例绑定',
  protocol_incompatible: '通信协议版本不兼容，请更新来宾代理',
  control_disconnected: '控制连接已断开，等待重新连接',
}[status.value?.reasonCode] || '请检查来宾服务状态'));
const systemName = computed(() => [environment.value.distribution || environment.value.os, environment.value.osVersion].filter(Boolean).join(' ') || '—');

function formatTime(value) {
  if (!value) return '—';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false });
}

async function refresh() {
  const request = ++generation;
  loading.value = true;
  try {
    if (!store.hasGuestStatusApi) {
      status.value = { state: 'not_configured', reasonCode: 'legacy_controller' };
      return;
    }
    const result = await store.getGuestStatus();
    if (disposed || request !== generation) return;
    status.value = result;
    error.value = '';
    if (store.hasGuestFailoverApi && !saving.value) {
      try {
        const value = await store.getGuestFailover();
        if (disposed || request !== generation) return;
        failover.value = value;
        policyError.value = '';
        if (!dirty.value && value?.policy) {
          draft.value = { mode: value.policy.mode, ports: value.policy.ports, probeTarget: value.policy.probeTarget || '' };
        }
      } catch (cause) {
        if (!disposed && request === generation) policyError.value = cause?.message || String(cause);
      }
    }
  } catch (cause) {
    if (disposed || request !== generation) return;
    error.value = cause?.message || String(cause);
    status.value = null;
  } finally {
    if (!disposed && request === generation) loading.value = false;
  }
}

async function savePolicy(active) {
  if (!canWrite.value || saving.value) return;
  const instance = store.host.id;
  const request = ++saveGeneration;
  generation++;
  loading.value = false;
  saveError.value = '';
  saving.value = true;
  policyError.value = '';
  const value = { ...draft.value };
  if (typeof active === 'boolean') {
    value.mode = 'manual';
    value.active = active;
  }
  try {
    await store.setGuestFailover(value);
    if (disposed || store.host.id !== instance || request !== saveGeneration) return;
    dirty.value = false;
    draft.value = { mode: value.mode, ports: value.ports, probeTarget: value.probeTarget };
  } catch (cause) {
    if (!disposed && store.host.id === instance && request === saveGeneration) saveError.value = cause?.message || String(cause);
  } finally {
    if (!disposed && store.host.id === instance && request === saveGeneration) {
      saving.value = false;
      await refresh();
    }
  }
}

function schedule() {
  timer = setTimeout(async () => {
    if (document.visibilityState === 'visible' && !loading.value) await refresh();
    if (!disposed) schedule();
  }, 10000);
}

watch(() => store.host.id, () => {
  growing.value = false;
  growthMessage.value = '';
  saveGeneration++;
  saveError.value = '';
  status.value = null;
  error.value = '';
  failover.value = null;
  policyError.value = '';
  saving.value = false;
  dirty.value = false;
  draft.value = { mode: 'disabled', ports: 'all', probeTarget: '' };
  refresh();
});
onMounted(() => { refresh(); schedule(); });
onBeforeUnmount(() => {
  disposed = true;
  generation++;
  saveGeneration++;
  clearTimeout(timer);
});
</script>

<style scoped>
.guest-service__error { margin-bottom: 16px; }
.guest-service__hint { color: var(--mmui-text-soft); margin: 0; line-height: 1.7; }
.guest-service__hint + * { margin-top: 16px; }
:deep(.ant-descriptions-item-label) { color: var(--mmui-text-soft); }
:deep(.ant-descriptions-item-content), :deep(.ant-tag) { overflow-wrap: anywhere; white-space: normal; }
:deep(.ant-form) { margin-top: var(--mmui-space-2); }
:deep(.ant-input) { max-width: 440px; }
</style>
