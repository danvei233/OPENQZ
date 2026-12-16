<script setup lang="ts">
import { ListTree, Search } from 'lucide-vue-next'
import { computed, onActivated, ref, watch } from 'vue'

import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from '../components/ui/accordion'
import { Badge } from '../components/ui/badge'
import Button from '../components/ui/Button.vue'
import Input from '../components/ui/Input.vue'

interface Permission {
  key: string
  label: string
}

interface PermissionGroup {
  key: string
  label: string
  entries: (Permission & { description: string, action: string })[]
}

const props = defineProps<{
  api: { permissions: () => Promise<Permission[]> }
  active: boolean
}>()

// The server response defines the available entries. This information describes their current uses.
const groupLabels: Record<string, string> = {
  'nodes': '节点管理',
  'customers': '客户管理',
  'instances': '云主机管理',
  'tasks': '任务中心',
  'settings': '站点与到期设置',
  'admins': '管理员管理',
  'roles': '权限组管理',
  'resources': '资源目录',
  'audit-logs': '操作日志',
}
const descriptions: Record<string, string> = {
  'nodes.read': '查看节点列表、节点监控和网络监控。',
  'nodes.write': '添加、编辑和删除节点，以及重下发网络规则。',
  'customers.read': '查看客户账号及其状态。',
  'customers.write': '添加、编辑和删除客户，停用账号并设置单实例登录策略。',
  'instances.read': '查看云主机、网络配置、规则和实例任务。',
  'instances.write': '开通、修改规格、续期、分配客户，管理电源、迁移、IP 和转发规则，以及删除实例。',
  'tasks.read': '查看任务中心记录及任务处理结果。',
  'settings.read': '查看站点配置及到期策略。',
  'settings.write': '更新站点配置和到期策略，以及上传站点图片。',
  'admins.read': '查看管理员列表和回收站。',
  'admins.write': '创建、编辑和停用管理员，分配权限组或直接权限，以及归档、恢复和彻底删除管理员。',
  'roles.read': '查看权限组列表和回收站；在管理台还可打开权限目录。',
  'roles.write': '创建、编辑、归档、恢复和彻底删除权限组；可在自身授权范围内为权限组分配权限。',
  'resources.read': '查看地区、线路、IP 池、地址、镜像和套餐。',
  'resources.write': '新增、修改和删除资源目录中的条目，以及批量添加 IP。',
  'audit-logs.read': '查看操作日志。',
  'audit-logs.write': '清空操作日志。',
}

const rows = ref<Permission[]>([])
const loading = ref(false)
const error = ref('')

async function refresh() {
  if (!props.active || loading.value)
    return
  loading.value = true
  error.value = ''
  try {
    rows.value = await props.api.permissions()
  }
  catch (failure) {
    error.value = failure instanceof Error ? failure.message : '加载权限目录失败。'
  }
  finally {
    loading.value = false
  }
}

watch(() => props.active, refresh, { immediate: true })
onActivated(refresh)

const query = ref('')
const expanded = ref<string[]>([])
const groups = computed(() => {
  const grouped = new Map<string, PermissionGroup>()
  for (const permission of rows.value) {
    const [scope = '', action] = permission.key.split('.', 2)
    const key = scope || permission.key
    if (!grouped.has(key)) {
      const label = Object.hasOwn(groupLabels, key) ? groupLabels[key]! : `其他权限 · ${key}`
      grouped.set(key, { key, label, entries: [] })
    }
    grouped.get(key)!.entries.push({
      ...permission,
      action: action === 'read' ? '查看' : action === 'write' ? '管理' : '权限',
      description: Object.hasOwn(descriptions, permission.key) ? descriptions[permission.key]! : '用于此功能的服务端权限检查。',
    })
  }
  return [...grouped.values()]
})
const visibleGroups = computed(() => {
  const search = query.value.trim().toLowerCase()
  if (!search)
    return groups.value
  return groups.value.map(group => ({
    ...group,
    entries: group.label.toLowerCase().includes(search)
      ? group.entries
      : group.entries.filter(permission => [permission.key, permission.label, permission.description, permission.action].some(value => value.toLowerCase().includes(search))),
  })).filter(group => group.entries.length)
})
const visibleCount = computed(() => visibleGroups.value.reduce((count, group) => count + group.entries.length, 0))

function expandAll() {
  expanded.value = visibleGroups.value.map(group => group.key)
}

watch(visibleGroups, () => {
  if (query.value.trim())
    expandAll()
})
</script>

<template>
  <PageHeader
    :icon="ListTree" label="系统管理" title="权限目录" :busy="loading"
    @refresh="refresh"
  />
  <section class="surface p-4 sm:p-6">
    <div class="flex flex-wrap items-center gap-2">
      <label class="search mr-auto"><Search /><Input v-model="query" placeholder="按名称、权限键或操作搜索" aria-label="搜索权限" /></label>
      <Button variant="outline" size="sm" aria-label="展开全部" :disabled="!visibleGroups.length" @click="expandAll">
        展开全部
      </Button>
      <Button variant="outline" size="sm" aria-label="折叠全部" :disabled="!expanded.length" @click="expanded = []">
        折叠全部
      </Button>
    </div>
    <Feedback
      :loading="loading && !rows.length" :error="error" :empty="!visibleGroups.length"
      :empty-title="query.trim() ? '未找到匹配的权限' : '暂无已注册权限'"
    />
    <template v-if="visibleGroups.length">
      <div class="muted mt-4 text-sm" aria-live="polite">
        {{ visibleGroups.length }} 个分组 · {{ visibleCount }} 项权限
      </div>
      <Accordion v-model="expanded" type="multiple" class="mt-3">
        <AccordionItem v-for="group in visibleGroups" :key="group.key" :value="group.key">
          <AccordionTrigger>
            <span>{{ group.label }} <span class="muted ml-2 font-normal">{{ group.entries.length }} 项</span></span>
          </AccordionTrigger>
          <AccordionContent>
            <ul class="divide-y rounded-md border">
              <li v-for="entry in group.entries" :key="entry.key" class="flex flex-wrap items-start gap-3 px-4 py-3">
                <Badge :variant="entry.action === '管理' ? 'secondary' : 'outline'">
                  {{ entry.action }}
                </Badge>
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                    <span class="font-medium">{{ entry.label }}</span><code class="muted text-xs">{{ entry.key }}</code>
                  </div>
                  <p class="muted mt-1">
                    {{ entry.description }}
                  </p>
                </div>
              </li>
            </ul>
          </AccordionContent>
        </AccordionItem>
      </Accordion>
    </template>
  </section>
</template>
