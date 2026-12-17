<template>
  <main class="mmui-theme-root picker" :data-mmui-theme="mode" :style="getMmuiCssVars(mode)">
    <div class="mmui-bg" aria-hidden="true"></div>
    <div class="picker-content">
      <a-flex align="center" justify="space-between" wrap="wrap" :gap="12">
        <h1><BrandLogo />我的云主机</h1>
        <a-space>
          <span class="username">{{ username }}</span>
          <DevCardMaterial v-if="DevCardMaterial && !isDark" />
          <a-button type="text" :aria-label="isDark ? '切换浅色模式' : '切换深色模式'" @click="toggleDarkMode"><BulbOutlined /></a-button>
          <a-button type="text" @click="$emit('logout')"><LogoutOutlined />退出</a-button>
        </a-space>
      </a-flex>
      <div class="filters">
        <a-input v-model:value="search" allow-clear placeholder="搜索主机名称、编号或系统" aria-label="搜索云主机">
          <template #prefix><SearchOutlined /></template>
        </a-input>
        <a-select v-model:value="status" :options="states" aria-label="实例状态" />
        <a-button :loading="loading" @click="$emit('reload')"><ReloadOutlined />刷新</a-button>
      </div>
      <a-alert v-if="error" :message="error" type="error" show-icon />
      <a-spin :spinning="loading">
        <a-empty v-if="!loading && !filtered.length && !error" :description="instances.length ? '没有符合条件的云主机' : '当前账号还没有云主机'" />
        <div class="machines">
          <a-card v-for="vm in filtered" :key="vm.id" :bordered="false">
            <a-flex align="center" justify="space-between" :gap="10">
              <h2>{{ vm.name }}</h2>
              <a-badge :status="badge(vm.state)" :text="stateText(vm.state)" />
            </a-flex>
            <p>#{{ vm.id }} · {{ vm.console?.osName || vm.os || vm.osType || '系统未知' }}</p>
            <a-space wrap>
              <a-tag v-if="vm.cpu">{{ vm.cpu }} 核</a-tag>
              <a-tag v-if="vm.memoryMB">{{ vm.memoryMB / 1024 }} GB 内存</a-tag>
              <a-tag v-if="vm.diskGB">{{ vm.diskGB }} GB 存储</a-tag>
            </a-space>
            <a-divider />
            <a-flex align="center" justify="space-between" wrap="wrap" :gap="10">
              <span>{{ expiry(vm.expiresAt) }}</span>
              <a-button type="primary" :disabled="loading" :aria-label="`管理 ${vm.name}`" @click="$emit('select', vm.id)">
                进入控制台 <ArrowRightOutlined />
              </a-button>
            </a-flex>
          </a-card>
        </div>
      </a-spin>
    </div>
  </main>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { ArrowRightOutlined, BulbOutlined, LogoutOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons-vue'
import BrandLogo from '@/components/layout/BrandLogo.vue'
import DevCardMaterial from '@/dev/cardMaterial'
import { stateText } from '@/api/adapters/openqzAdapter'
import { useThemeMode } from '@/composables/useThemeMode'
import { getMmuiCssVars } from '@/theme/themeCssVars'

const props = defineProps({ instances: Array, username: String, error: String, loading: Boolean })
defineEmits(['select', 'reload', 'logout'])
const { mode, isDark, toggleDarkMode } = useThemeMode()
const search = ref('')
const status = ref('')
const states = computed(() => [
  { value: '', label: '全部状态' },
  ...Array.from(new Set(props.instances.map(vm => vm.state).filter(Boolean)), value => ({ value, label: stateText(value) })),
])
watch(states, options => {
  if (!options.some(item => item.value === status.value)) status.value = ''
})
const filtered = computed(() => {
  const query = search.value.trim().toLowerCase()
  return props.instances.filter(vm => (!status.value || vm.state === status.value) &&
    [vm.name, vm.id, vm.os, vm.osType, vm.console?.osName].some(value => String(value ?? '').toLowerCase().includes(query)))
})
function badge(state) {
  return ({ running: 'success', failed: 'error', locked: 'warning', provisioning: 'processing' })[state] || 'default'
}
function expiry(value) {
  return value && Number.isFinite(Date.parse(value)) ? `${new Date(value).toLocaleDateString('zh-CN')} 到期` : '未设置到期时间'
}
</script>

<style scoped>
.picker { min-height: 100vh; padding: clamp(30px, 10vh, 104px) 20px; color: var(--mmui-text-soft); }
.picker-content { position: relative; max-width: 1120px; margin: auto; }
h1, h2 { margin: 0; color: var(--mmui-card-title); font-weight: 600; overflow-wrap: anywhere; }
h1 { display: flex; align-items: center; gap: 10px; font-size: 26px; }
h1 svg { width: 38px; }
h2 { font-size: 18px; }
.username { display: block; max-width: 40vw; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.filters { display: grid; grid-template-columns: minmax(0, 1fr) 134px auto; gap: 12px; margin: 28px 0 20px; }
.machines { display: grid; gap: 18px; grid-template-columns: repeat(auto-fill, minmax(min(330px, 100%), 1fr)); }
.machines .ant-card { min-width: 0; color: var(--mmui-text-soft); }
.ant-badge { flex: none; }
p { margin: 6px 0 18px; overflow-wrap: anywhere; }
.ant-divider { margin: 20px 0 16px; }
.ant-empty { padding: 60px 0; }
@media (max-width: 560px) {
  .picker { padding: 32px 14px; }
  .filters { grid-template-columns: 1fr auto; }
  .filters .ant-input-affix-wrapper { grid-column: 1 / -1; }
  .machines :deep(.ant-card-body) { padding: 16px; }
}
</style>
