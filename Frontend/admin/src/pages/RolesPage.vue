<script setup>
import { Archive, Plus, ShieldCheck } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'

import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import CatalogTools from '../components/CatalogTools.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import PermissionPicker from '../components/PermissionPicker.vue'
import RecycleBin from '../components/RecycleBin.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { displayTime } from '../lib/display.js'
import { useAdminAccess } from '../lib/useAdminAccess.js'
import { useCollection } from '../lib/useCollection.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean })
const { accessError, refreshAccess, can, canGrant } = useAdminAccess(props.api, () => props.active)
const { rows, loading, error, refresh } = useCollection(props.api.roles, () => props.active)
const canWrite = computed(() => can('roles.write'))
const showRecycle = ref(false)
const recycleView = ref(null)
const query = ref('')
const filtered = computed(() => rows.value.filter(row => `${row.id} ${row.name} ${row.description || ''}`.toLowerCase().includes(query.value.trim().toLowerCase())))
const form = reactive({ id: '', name: '', description: '', permissions: [] })
const open = ref(false)
const permissionsOnly = ref(false)
const saving = ref(false)
const formError = ref('')
const actionError = ref('')
const deleteOpen = ref(false)
const deleteTarget = ref(null)
const deleting = ref(false)
const success = ref('')
const { rows: permissions, loading: permissionsLoading, error: permissionsError } = useCollection(props.api.permissions, () => props.active && canWrite.value && open.value)
const permissionOptions = computed(() => permissions.value.filter(permission => can(permission.key)))
const canEdit = role => canWrite.value && canGrant(role?.permissions)

async function refreshPage() {
  if (showRecycle.value) {
    await Promise.all([refreshAccess(), recycleView.value?.refresh()])
    return
  }
  await Promise.all([refresh(), refreshAccess()])
}

function edit(role, assign = false) {
  if (!canEdit(role))
    return
  Object.assign(form, {
    id: role?.id || '',
    name: role?.name || '',
    description: role?.description || '',
    permissions: [...(role?.permissions || [])],
  })
  permissionsOnly.value = assign
  formError.value = ''
  open.value = true
}

async function save() {
  const target = rows.value.find(role => role.id === form.id)
  if (saving.value || permissionsLoading.value || permissionsError.value || (form.id && !target) || !canEdit(target) || !canGrant(form.permissions))
    return
  saving.value = true
  formError.value = ''
  try {
    const payload = { name: form.name.trim(), description: form.description.trim(), permissions: form.permissions }
    if (form.id)
      await props.api.updateRole(form.id, payload)
    else await props.api.createRole(payload)
    success.value = form.id ? '权限组已更新' : '权限组已创建'
    open.value = false
    await refreshPage()
  }
  catch (failure) {
    formError.value = failure.message
  }
  finally {
    saving.value = false
  }
}

function confirmRemove(role) {
  if (!role || !canEdit(role))
    return
  deleteTarget.value = role
  actionError.value = ''
  deleteOpen.value = true
}

async function remove(role) {
  if (deleting.value || !role || !canEdit(role))
    return
  deleting.value = true
  actionError.value = ''
  try {
    await props.api.deleteRole(role.id)
    success.value = '权限组已移入回收站'
    deleteOpen.value = false
    await refresh()
  }
  catch (failure) {
    actionError.value = failure.message
  }
  finally { deleting.value = false }
}
</script>

<template>
  <PageHeader :icon="ShieldCheck" title="权限组管理" :busy="loading || deleting" @refresh="refreshPage" />
  <section class="surface">
    <CatalogTools :busy="loading || deleting" @search="refreshPage" @reset="query = ''">
      <Input v-model="query" placeholder="角色名称" aria-label="搜索权限组" />
      <template #actions>
        <Button v-if="canWrite" @click="edit()">
          <Plus />添加权限组
        </Button>
        <Button variant="outline" :disabled="deleting" @click="showRecycle = true">
          <Archive />回收站
        </Button>
      </template>
    </CatalogTools>
    <Feedback :loading="loading && !rows.length" :error="error || accessError || actionError" :success="success" :empty="!filtered.length" empty-title="暂无权限组" />
    <div v-if="filtered.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>ID</TableHead><TableHead>角色名称</TableHead><TableHead>描述</TableHead><TableHead>创建时间</TableHead><TableHead>更新时间</TableHead><TableHead v-if="canWrite" pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="role in filtered" :key="role.id">
            <TableCell class="identifier">
              {{ role.id }}
            </TableCell>
            <TableCell>{{ role.name }}</TableCell><TableCell>{{ role.description || '—' }}</TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(role.createdAt) }}
            </TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(role.updatedAt) }}
            </TableCell>
            <TableCell v-if="canWrite" pinned-action>
              <div v-if="canEdit(role)" class="flex gap-2">
                <Button variant="outline" size="sm" @click="edit(role)">
                  编辑
                </Button><Button variant="outline" size="sm" @click="edit(role, true)">
                  分配权限
                </Button><Button variant="destructive" size="sm" @click="confirmRemove(role)">
                  移入回收站
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </section>
  <Dialog v-model:open="showRecycle" title="权限组回收站" :busy="recycleView?.busy" wide>
    <RecycleBin
      v-if="showRecycle" ref="recycleView" :active="active && showRecycle" :can-write="canWrite" :can-manage="canEdit"
      title="权限组回收站" identity="id" name="name" detail="description" name-label="角色名称" detail-label="描述"
      :load-rows="() => api.recycledRoles()" :restore-row="id => api.restoreRole(id)"
      :purge-row="id => api.purgeRole(id)" :refresh-live="refresh"
    />
    <div class="dialog-actions">
      <Button variant="outline" :disabled="recycleView?.busy" @click="showRecycle = false">
        返回列表
      </Button>
    </div>
  </Dialog>
  <Dialog v-if="canWrite" v-model:open="open" :title="permissionsOnly ? `分配权限 · ${form.name}` : form.id ? '编辑权限组' : '添加权限组'" :busy="saving" wide>
    <form class="dialog-form" @submit.prevent="save">
      <template v-if="!permissionsOnly">
        <label class="field">名称<Input v-model="form.name" required maxlength="80" /></label>
        <label class="field">说明<Input v-model="form.description" maxlength="255" /></label>
      </template>
      <fieldset class="field">
        <legend>权限</legend>
        <PermissionPicker v-if="!permissionsError && permissionOptions.length" v-model="form.permissions" :options="permissionOptions" :disabled="saving || permissionsLoading" />
        <p v-else-if="!permissionsError" class="muted text-sm">
          {{ permissionsLoading ? '正在加载权限…' : '暂无可分配的权限。' }}
        </p>
      </fieldset>
      <Feedback :error="formError || permissionsError" />
      <div class="dialog-actions">
        <Button variant="outline" :disabled="saving" @click="open = false">
          取消
        </Button><Button type="submit" :disabled="saving || permissionsLoading || !!permissionsError || !canGrant(form.permissions)">
          {{ saving ? '保存中…' : '保存' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <ConfirmDialog v-if="canWrite" v-model:open="deleteOpen" title="将权限组移入回收站" description="请确认该权限组已解除管理员关联。" confirm-text="确认移入回收站" :busy="deleting" :error="actionError" @confirm="remove(deleteTarget)" />
</template>
