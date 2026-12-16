<script setup>
import { Archive, Plus, Trash2, UsersRound } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'

import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import CatalogTools from '../components/CatalogTools.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import PermissionPicker from '../components/PermissionPicker.vue'
import RecycleBin from '../components/RecycleBin.vue'
import Badge from '../components/ui/Badge.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { businessId } from '../lib/businessId.mjs'
import { displayTime } from '../lib/display.js'
import { useAdminAccess } from '../lib/useAdminAccess.js'
import { useCollection } from '../lib/useCollection.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean })
const { actor, accessError, refreshAccess, can, canGrant } = useAdminAccess(props.api, () => props.active)
const { rows, loading, error, refresh } = useCollection(props.api.admins, () => props.active)
const canWrite = computed(() => can('admins.write'))
const canReadRoles = computed(() => can('roles.read'))
const showRecycle = ref(false)
const recycleView = ref(null)
const query = ref('')
const filtered = computed(() => rows.value.filter(row => `${row.username} ${row.displayName || ''}`.toLowerCase().includes(query.value.trim().toLowerCase())))
const form = reactive({ originalId: '', username: '', displayName: '', password: '', disabled: false, super: false, originalRoleIds: [], roleIds: [], permissions: [] })
const open = ref(false)
const editorSection = ref('')
const saving = ref(false)
const formError = ref('')
const actionError = ref('')
const deleteOpen = ref(false)
const deleteTarget = ref(null)
const deleting = ref(false)
const batchOpen = ref(false)
const batchDeleting = ref(false)
const batchTargets = ref([])
const batchResults = ref([])
const selectedIds = ref([])
const success = ref('')
const { rows: roles, loading: rolesLoading, error: rolesError, refresh: refreshRoles } = useCollection(props.api.roles, () => props.active && canReadRoles.value)
const { rows: permissions, loading: permissionsLoading, error: permissionsError } = useCollection(props.api.permissions, () => props.active && canWrite.value && open.value)
const roleOptions = computed(() => roles.value.filter(role => canGrant(role.permissions)))
const permissionOptions = computed(() => permissions.value.filter(permission => can(permission.key)))
const roleCatalogUnavailable = computed(() => canReadRoles.value && Boolean(rolesError.value))
const unlistedRoleCount = computed(() => form.roleIds.filter(id => !roleOptions.value.some(role => businessId(role.id) === id)).length)
const showIdentifiers = computed(() => rows.value.some(admin => admin.id != null))
const adminIdentity = admin => businessId(admin?.id) || admin?.username || ''
const canEdit = admin => canWrite.value && (!admin?.super || actor.value?.super)
const canDelete = admin => admin && canEdit(admin) && admin.username !== actor.value?.username
const selectableIds = computed(() => filtered.value.filter(canDelete).map(adminIdentity))
const selected = computed(() => selectableIds.value.filter(id => selectedIds.value.includes(id)))
const allSelected = computed(() => selected.value.length > 0 && selected.value.length === selectableIds.value.length)
const deleteBusy = computed(() => deleting.value || batchDeleting.value)

watch(selectableIds, (ids) => {
  const eligible = new Set(ids)
  selectedIds.value = selectedIds.value.filter(id => eligible.has(id))
})

function roleNames(admin) {
  if (admin.super)
    return '超级管理员'
  const ids = (admin.roleIds || []).map(businessId)
  const names = canReadRoles.value && !rolesError.value ? roles.value.filter(role => ids.includes(businessId(role.id))).map(role => role.name) : []
  const missing = ids.length - names.length
  if (missing)
    names.push(names.length ? `另有 ${missing} 个权限组` : `已分配 ${missing} 个权限组`)
  return names.join('、') || '—'
}

function canManageArchived(admin) {
  if (!canDelete(admin) || !canGrant(admin.permissions))
    return false
  if (!canReadRoles.value || rolesError.value)
    return true
  const ids = (admin.roleIds || []).map(businessId)
  return roles.value.every(role => !ids.includes(businessId(role.id)) || canGrant(role.permissions))
}

async function refreshPage() {
  if (showRecycle.value) {
    await Promise.all([refreshAccess(), recycleView.value?.refresh()])
    return
  }
  await Promise.all([refresh(), refreshAccess()])
  if (canReadRoles.value)
    await refreshRoles()
}

function edit(admin, section = '') {
  if (!canEdit(admin))
    return
  Object.assign(form, {
    originalId: adminIdentity(admin),
    username: admin?.username || '',
    displayName: admin?.displayName || '',
    password: '',
    disabled: Boolean(admin?.disabled),
    super: Boolean(admin?.super),
    originalRoleIds: (admin?.roleIds || []).map(businessId).filter(Boolean),
    roleIds: (admin?.roleIds || []).map(businessId).filter(Boolean),
    permissions: [...(admin?.permissions || [])],
  })
  editorSection.value = section
  formError.value = ''
  open.value = true
  if (canReadRoles.value && rolesError.value)
    refreshRoles()
}

async function save() {
  const target = rows.value.find(admin => adminIdentity(admin) === form.originalId)
  if (saving.value || (form.originalId && !target) || !canEdit(target) || (form.super && !actor.value?.super))
    return
  saving.value = true
  formError.value = ''
  try {
    const payload = {
      username: form.username.trim(),
      displayName: form.displayName.trim(),
      disabled: form.disabled,
      super: form.super,
      roleIds: canReadRoles.value ? form.roleIds : form.originalRoleIds,
      permissions: form.permissions,
    }
    if (form.password)
      payload.password = form.password
    if (form.originalId)
      await props.api.updateAdmin(form.originalId, payload)
    else await props.api.createAdmin(payload)
    success.value = form.originalId ? '管理员已更新' : '管理员已创建'
    open.value = false
    await refresh()
    if (target?.username === actor.value?.username)
      await refreshAccess()
  }
  catch (failure) {
    formError.value = failure.message
  }
  finally {
    saving.value = false
  }
}

function confirmRemove(admin) {
  if (deleteBusy.value || !canDelete(admin))
    return
  deleteTarget.value = admin
  actionError.value = ''
  deleteOpen.value = true
}

async function remove(admin) {
  if (deleteBusy.value || !canDelete(admin))
    return
  deleting.value = true
  actionError.value = ''
  try {
    await props.api.deleteAdmin(adminIdentity(admin))
    success.value = '管理员已移入回收站'
    deleteOpen.value = false
    await refresh()
  }
  catch (failure) {
    actionError.value = failure.message
  }
  finally { deleting.value = false }
}

function toggleAll(checked) {
  if (!deleteBusy.value)
    selectedIds.value = checked ? [...selectableIds.value] : []
}

function confirmBatchRemove() {
  if (!selected.value.length || deleteBusy.value)
    return
  batchTargets.value = filtered.value
    .filter(admin => selected.value.includes(adminIdentity(admin)))
    .map(admin => ({ id: adminIdentity(admin), username: admin.username }))
  batchOpen.value = true
}

async function removeBatch() {
  if (!batchOpen.value || !canWrite.value || deleteBusy.value || !batchTargets.value.length)
    return
  batchDeleting.value = true
  actionError.value = ''
  success.value = ''
  batchResults.value = []
  try {
    for (const { id, username } of batchTargets.value) {
      const target = rows.value.find(admin => adminIdentity(admin) === id)
      if (!canDelete(target)) {
        batchResults.value.push({ username, message: '已跳过：账号已不在可删除范围内', failed: true })
        continue
      }
      try {
        await props.api.deleteAdmin(id)
        batchResults.value.push({ username, message: '已移入回收站' })
      }
      catch (failure) {
        batchResults.value.push({ username, message: `移入失败：${failure?.message || '请求失败'}`, failed: true })
      }
    }
    selectedIds.value = []
    batchOpen.value = false
    await refresh()
  }
  finally {
    batchDeleting.value = false
  }
}
</script>

<template>
  <PageHeader :icon="UsersRound" title="管理员管理" :busy="loading || deleteBusy" @refresh="refreshPage" />
  <section class="surface">
    <CatalogTools :busy="loading || deleteBusy" @search="refreshPage" @reset="query = ''">
      <Input v-model="query" placeholder="账号" aria-label="搜索管理员" />
      <template #actions>
        <Button v-if="canWrite" :disabled="batchDeleting" @click="edit()">
          <Plus />添加管理员
        </Button>
        <Button v-if="canWrite" variant="outline" :disabled="!selected.length || deleteBusy" @click="confirmBatchRemove">
          <Trash2 />批量删除
        </Button>
        <Button variant="outline" :disabled="deleteBusy" @click="showRecycle = true">
          <Archive />回收站
        </Button>
        <span v-if="selected.length" class="muted text-sm">已选 {{ selected.length }} 位</span>
      </template>
    </CatalogTools>
    <Feedback :loading="loading && !rows.length" :error="error || accessError || actionError" :success="success" :empty="!filtered.length" empty-title="暂无管理员" />
    <div v-if="batchResults.length" class="space-y-2 px-5 py-4 text-sm" role="status">
      <p class="font-semibold">
        批量删除结果
      </p>
      <ul class="space-y-1" aria-label="批量删除结果">
        <li v-for="result in batchResults" :key="result.username" :class="result.failed ? 'text-destructive' : 'text-muted-foreground'">
          {{ result.username }} · {{ result.message }}
        </li>
      </ul>
    </div>
    <div v-if="filtered.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead v-if="canWrite" class="w-12">
              <input type="checkbox" aria-label="选择当前列表可删除的管理员" :checked="allSelected" :indeterminate="selected.length > 0 && !allSelected" :disabled="!selectableIds.length || deleteBusy" @change="toggleAll($event.target.checked)">
            </TableHead>
            <TableHead v-if="showIdentifiers">
              ID
            </TableHead><TableHead>账号</TableHead><TableHead>昵称</TableHead><TableHead>状态</TableHead><TableHead>创建时间</TableHead><TableHead>更新时间</TableHead><TableHead v-if="canWrite" pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="admin in filtered" :key="adminIdentity(admin)">
            <TableCell v-if="canWrite">
              <input v-model="selectedIds" type="checkbox" :aria-label="`选择 ${admin.username}`" :value="adminIdentity(admin)" :disabled="!canDelete(admin) || deleteBusy">
            </TableCell>
            <TableCell v-if="showIdentifiers">
              {{ admin.id ?? '—' }}
            </TableCell><TableCell>{{ admin.username }}</TableCell><TableCell>{{ admin.displayName || '—' }}</TableCell>
            <TableCell>
              <Badge :tone="admin.disabled ? 'neutral' : 'positive'" :title="roleNames(admin)">
                {{ admin.disabled ? '已停用' : '启用' }}
              </Badge>
            </TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(admin.createdAt) }}
            </TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(admin.updatedAt) }}
            </TableCell>
            <TableCell v-if="canWrite" pinned-action>
              <div class="flex gap-2">
                <Button v-if="canEdit(admin)" variant="outline" size="sm" :disabled="batchDeleting" @click="edit(admin)">
                  编辑
                </Button><Button v-if="canEdit(admin) && canReadRoles && !admin.super" variant="outline" size="sm" :disabled="batchDeleting" @click="edit(admin, 'roles')">
                  分配权限组
                </Button><Button v-if="canEdit(admin) && !admin.super" variant="outline" size="sm" :disabled="batchDeleting" @click="edit(admin, 'permissions')">
                  分配权限
                </Button><Button v-if="canDelete(admin)" variant="destructive" size="sm" :disabled="deleteBusy" @click="confirmRemove(admin)">
                  移入回收站
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </section>
  <Dialog v-model:open="showRecycle" title="管理员回收站" :busy="recycleView?.busy" wide>
    <RecycleBin
      v-if="showRecycle" ref="recycleView" :active="active && showRecycle" :can-write="canWrite" :can-manage="canManageArchived"
      title="管理员回收站" :identity="adminIdentity" name="username" detail="displayName" name-label="账号" detail-label="昵称"
      :load-rows="() => api.recycledAdmins()" :restore-row="id => api.restoreAdmin(id)"
      :purge-row="id => api.purgeAdmin(id)" :refresh-live="refresh"
    />
    <div class="dialog-actions">
      <Button variant="outline" :disabled="recycleView?.busy" @click="showRecycle = false">
        返回列表
      </Button>
    </div>
  </Dialog>
  <Dialog v-if="canWrite" v-model:open="open" :title="editorSection === 'roles' ? `分配权限组 · ${form.username}` : editorSection === 'permissions' ? `分配权限 · ${form.username}` : form.originalId ? '编辑管理员' : '添加管理员'" :busy="saving" wide>
    <form class="dialog-form" @submit.prevent="save">
      <template v-if="!editorSection">
        <div class="form-grid">
          <label class="field">账号<Input v-model="form.username" required maxlength="64" :disabled="!!form.originalId" autocomplete="off" /></label>
          <label class="field">显示名称<Input v-model="form.displayName" required maxlength="120" /></label>
        </div>
        <label class="field">{{ form.originalId ? '重置密码（留空保持当前密码）' : '初始密码' }}<Input v-model="form.password" :required="!form.originalId" type="password" minlength="8" maxlength="72" autocomplete="new-password" /></label>
        <div class="flex gap-6">
          <label class="flex items-center gap-2"><input v-model="form.disabled" type="checkbox">停用账号</label>
          <label v-if="actor?.super" class="flex items-center gap-2"><input v-model="form.super" type="checkbox">超级管理员</label>
        </div>
      </template>
      <fieldset v-if="editorSection !== 'permissions' && canReadRoles && !roleCatalogUnavailable" class="field">
        <legend>权限组</legend>
        <div v-if="roleOptions.length" class="grid gap-3 sm:grid-cols-2">
          <label v-for="role in roleOptions" :key="role.id" class="flex items-center gap-2"><input v-model="form.roleIds" type="checkbox" :value="businessId(role.id)">{{ role.name }}</label>
        </div>
        <p v-else class="muted text-sm">
          {{ rolesLoading ? '正在加载权限组…' : '暂无可分配的权限组。' }}
        </p>
        <p v-if="unlistedRoleCount" class="muted text-sm">
          另有 {{ unlistedRoleCount }} 个现有分配将保留。
        </p>
      </fieldset>
      <p v-else-if="editorSection !== 'permissions' && (roleCatalogUnavailable || form.originalRoleIds.length)" class="muted text-sm">
        {{ roleCatalogUnavailable ? '权限组列表加载失败，现有分配将保留。' : `现有的 ${form.originalRoleIds.length} 个权限组分配将保留。` }}
      </p>
      <fieldset v-if="editorSection !== 'roles'" class="field">
        <legend>直接授权</legend>
        <PermissionPicker v-if="!permissionsError && permissionOptions.length" v-model="form.permissions" :options="permissionOptions" :disabled="saving" />
        <p v-else class="muted text-sm">
          {{ permissionsError ? '直接授权列表加载失败，现有授权将保留。' : (permissionsLoading ? '正在加载直接授权…' : '暂无可分配的直接授权。') }}
        </p>
      </fieldset>
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button variant="outline" :disabled="saving" @click="open = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          {{ saving ? '保存中…' : '保存' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <ConfirmDialog v-if="canWrite" v-model:open="deleteOpen" title="将管理员移入回收站" description="移入回收站后，该管理员的登录会话将失效。" confirm-text="确认移入回收站" :busy="deleting" :error="actionError" @confirm="remove(deleteTarget)" />
  <Dialog v-if="canWrite" v-model:open="batchOpen" title="批量移入回收站" :description="`将以下 ${batchTargets.length} 位管理员移入回收站，其登录会话将失效。`" :busy="batchDeleting">
    <ul class="max-h-48 list-disc space-y-1 overflow-auto pl-5 text-sm" aria-label="待删除的管理员">
      <li v-for="target in batchTargets" :key="target.id">
        {{ target.username }}
      </li>
    </ul>
    <div class="dialog-actions">
      <Button variant="outline" :disabled="batchDeleting" @click="batchOpen = false">
        取消
      </Button>
      <Button variant="destructive" :disabled="batchDeleting" @click="removeBatch">
        {{ batchDeleting ? `正在处理 ${batchResults.length} / ${batchTargets.length}` : '确认批量移入' }}
      </Button>
    </div>
  </Dialog>
</template>
