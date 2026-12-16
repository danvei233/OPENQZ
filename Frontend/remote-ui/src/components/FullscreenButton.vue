<script setup lang="ts">
import { Maximize, Minimize } from 'lucide-vue-next'
import { appFullscreen, fullscreen, toggleFullscreen } from '../lib/fullscreen'
</script>
<template>
  <button
    v-if="!appFullscreen"
    type="button"
    data-fullscreen
    :aria-label="fullscreen ? '退出全屏' : '全屏'"
    :title="fullscreen ? '退出全屏' : '全屏'"
    @click="toggleFullscreen"
  >
    <component :is="fullscreen ? Minimize : Maximize" :size="21" /><slot
      :fullscreen="fullscreen"
    />
  </button>
</template>
