<script setup lang="ts">
import { restoreOffer } from '../lib/fullscreen'
import FullscreenButton from './FullscreenButton.vue'
defineProps<{ showFullscreen: boolean; space?: number }>()
const emit = defineEmits<{ used: [] }>()
</script>
<template>
  <FullscreenButton
    class="temporary-fullscreen"
    :class="{ shown: showFullscreen || restoreOffer }"
    :inert="!showFullscreen && !restoreOffer"
    :style="{ '--keyboard-space': (space || 0) + 'px' }"
    @pointerdown.prevent
    @mousedown.prevent
    @click="emit('used')"
  />
</template>
<style scoped>
.temporary-fullscreen {
  position: absolute;
  right: 14px;
  bottom: calc(max(var(--keyboard-space), env(safe-area-inset-bottom)) + 30px);
  z-index: 5;
  display: grid;
  place-items: center;
  width: 42px;
  height: 42px;
  border-radius: 50%;
  color: white;
  background: #131820cc;
  box-shadow: 0 1px 5px #0003;
  backdrop-filter: blur(6px);
  touch-action: manipulation;
  pointer-events: none;
  opacity: 0;
  visibility: hidden;
  transition:
    opacity 0.22s ease,
    visibility 0s linear 0.22s;
}
.temporary-fullscreen.shown {
  pointer-events: auto;
  visibility: visible;
  opacity: 1;
  transition: opacity 0.14s ease;
}
.temporary-fullscreen:active {
  background: #111e;
}
.temporary-fullscreen :deep(svg) {
  pointer-events: none;
}
@media (hover: hover) and (min-width: 750px) {
  .temporary-fullscreen {
    bottom: calc(var(--keyboard-space) + 46px);
    right: 20px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .temporary-fullscreen,
  .temporary-fullscreen.shown {
    transition: none;
  }
}
</style>
