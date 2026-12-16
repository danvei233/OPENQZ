<script setup>
import { Plus, UsersRound } from 'lucide-vue-next'
import { computed, reactive, ref } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import CatalogTools from '../components/CatalogTools.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import Badge from '../components/ui/Badge.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { useCollection } from '../lib/useCollection.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean, permissions: { type: Array, default: () => [] } })
const canWrite = computed(() => props.permissions.includes('customers.write'))
const { rows, loading, error, refresh } = useCollection(props.api.customers, () => props.active)
const query = ref('')
const filtered = computed(() => rows.value.filter(row => `${row.username} ${row.displayName} ${row.id}`.toLowerCase().includes(query.value.trim().toLowerCase())))
const defaults = () => ({ id: '', username: '', displayName: '', password: '', disabled: false, disableInstanceLogin: false })
const form = reactive(defaults())
const open = ref(false)
const saving = ref(false)
const formError = ref('')
const success = ref('')
const actionError = ref('')
const deleteOpen = ref(false)
const deleteTarget = ref(null)
const deleting = ref(false)
function confirmRemove(customer) {
  deleteTarget.value = customer
  actionError.value = ''
  deleteOpen.value = true
}

function edit(customer) {
  Object.assign(form, defaults(), customer || {}, { password: '' })
  formError.value = ''
  open.value = true
}

async function save() {
  saving.value = true
  formError.value = ''
  success.value = ''
  try {
    const payload = {
      username: form.username.trim(),
      displayName: form.displayName.trim(),
      disabled: form.disabled,
      disableInstanceLogin: form.disableInstanceLogin,
    }
    if (form.password)
      payload.password = form.password
    if (form.id)
      await props.api.updateCustomer(form.id, payload)
    else await props.api.createCustomer(payload)
    success.value = form.id ? '客户已更新' : `已创建客户 ${form.displayName}`
    open.value = false
    Object.assign(form, defaults())
    await refresh()
  }
  catch (failure) { formError.value = failure.message }
  finally { saving.value = false }
}

async function remove(customer) {
  deleting.value = true
  actionError.value = ''
  try {
    await props.api.deleteCustomer(customer.id)
    success.value = '客户已删除'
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
  <PageHeader :icon="UsersRound" title="客户管理" :busy="loading" @refresh="refresh" />
  <section class="surface">
    <CatalogTools :busy="loading" @search="refresh" @reset="query = ''">
      <Input v-model="query" placeholder="客户账号" aria-label="搜索客户" />
      <template v-if="canWrite" #actions>
        <Button @click="edit()">
          <Plus />创建客户
        </Button>
      </template>
    </CatalogTools>
    <Feedback :loading="loading && !rows.length" :error="error || actionError" :empty="!filtered.length" :success="success" :empty-title="query ? '没有匹配的客户' : '暂无客户'" />
    <div v-if="filtered.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead scope="col">
              ID
            </TableHead><TableHead scope="col">
              账号
            </TableHead><TableHead scope="col">
              显示名称
            </TableHead><TableHead scope="col">
              状态
            </TableHead><TableHead v-if="canWrite" scope="col" pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="row in filtered" :key="row.id">
            <TableCell class="identifier">
              {{ row.id }}
            </TableCell>
            <TableCell>{{ row.username }}</TableCell>
            <TableCell class="font-semibold">
              {{ row.displayName || row.username }}
            </TableCell><TableCell>
              <Badge :tone="row.disabled ? 'neutral' : 'positive'">
                {{ row.disabled ? '已停用' : '可登录' }}
              </Badge>
            </TableCell><TableCell v-if="canWrite" pinned-action>
              <div class="flex gap-2">
                <Button variant="outline" size="sm" @click="edit(row)">
                  编辑
                </Button><Button variant="destructive" size="sm" @click="confirmRemove(row)">
                  删除
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </section>
  <Dialog v-if="canWrite" v-model:open="open" :title="form.id ? '编辑客户' : '创建客户'" :busy="saving">
    <form class="dialog-form" @submit.prevent="save">
      <label class="field">用户名<Input v-model="form.username" required autocomplete="off" maxlength="64" :disabled="!!form.id" /></label>
      <label class="field">显示名称<Input v-model="form.displayName" required maxlength="120" /></label>
      <label class="field">{{ form.id ? '重置密码（留空保持当前密码）' : '初始密码' }}<Input v-model="form.password" :required="!form.id" type="password" autocomplete="new-password" minlength="8" maxlength="72" /></label>
      <template v-if="form.id">
        <label class="flex items-center gap-2"><input v-model="form.disabled" type="checkbox">停用客户账号</label>
        <label v-if="form.disabled" class="field">名下云主机的单机登录
          <NativeSelect v-model="form.disableInstanceLogin">
            <option :value="false">允许单机登录</option>
            <option :value="true">停用单机登录</option>
          </NativeSelect>
        </label>
      </template>
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button variant="outline" :disabled="saving" @click="open = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          {{ saving ? '正在保存…' : '保存' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <ConfirmDialog v-if="canWrite" v-model:open="deleteOpen" title="删除客户" description="删除后该客户账号的登录会话将失效。已分配实例需先解除分配。" :busy="deleting" :error="actionError" @confirm="remove(deleteTarget)" />
</template>
