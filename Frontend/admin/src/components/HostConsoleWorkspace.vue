<script setup>
import { onMounted, ref } from 'vue'

import Button from './ui/Button.vue'

const props = defineProps({
  api: { type: Object, required: true },
  hostId: { type: [Number, String], required: true },
  title: { type: String, required: true },
})
const url = ref('')
const error = ref('')
const loading = ref(false)

async function connect() {
  loading.value = true
  error.value = ''
  try {
    const session = await props.api.hostConsoleSession(props.hostId)
    url.value = session.url
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    loading.value = false
  }
}

onMounted(connect)
</script>

<template>
  <div class="host-console-workspace">
    <div v-if="loading || error" class="host-console-status">
      <p v-if="loading">
        正在连接宿主机控制台…
      </p>
      <template v-else>
        <p role="alert">
          {{ error }}
        </p>
        <Button variant="outline" @click="connect">
          重新连接
        </Button>
      </template>
    </div>
    <iframe v-if="url" :src="url" :title="title" class="host-console-frame" />
  </div>
</template>

<style scoped>
.host-console-workspace {
  position: relative;
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
}
.host-console-frame {
  flex: 1;
  width: 100%;
  min-height: 0;
  border: 0;
  background: var(--background);
}
.host-console-status {
  padding: 1.5rem;
}
</style>
