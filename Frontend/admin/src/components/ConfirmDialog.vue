<script setup>
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'

defineProps({
  title: { type: String, required: true },
  description: { type: String, required: true },
  busy: Boolean,
  error: { type: String, default: '' },
  confirmText: { type: String, default: '确认删除' },
})
defineEmits(['confirm'])
const open = defineModel('open', { required: true })
</script>

<template>
  <Dialog v-model:open="open" :title="title" :description="description" :busy="busy">
    <p v-if="error" class="text-destructive" role="alert">
      {{ error }}
    </p>
    <div class="dialog-actions">
      <Button variant="outline" :disabled="busy" @click="open = false">
        取消
      </Button>
      <Button variant="destructive" :disabled="busy" @click="$emit('confirm')">
        {{ busy ? '处理中…' : confirmText }}
      </Button>
    </div>
  </Dialog>
</template>
