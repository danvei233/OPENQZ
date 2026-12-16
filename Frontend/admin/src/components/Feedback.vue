<script setup>
import { CircleAlert, CircleCheck, Inbox, LoaderCircle } from 'lucide-vue-next'

defineProps({ loading: Boolean, error: String, empty: Boolean, emptyTitle: { type: String, default: '暂无数据' }, emptyText: String, success: String })
</script>

<template>
  <div v-if="error" class="notice notice-error" role="alert">
    <CircleAlert />{{ error }}
  </div>
  <div v-if="success" class="notice notice-success" role="status">
    <CircleCheck />{{ success }}
  </div>
  <div v-if="loading" class="empty" role="status">
    <LoaderCircle class="animate-spin" />正在加载…
  </div>
  <div v-else-if="empty && !error" class="empty">
    <Inbox /><div class="font-semibold text-foreground">
      {{ emptyTitle }}
    </div><div v-if="emptyText">
      {{ emptyText }}
    </div>
  </div>
</template>
