<script setup lang="ts">
import { X } from 'lucide-vue-next'
import { appFullscreen, fullscreen } from '../lib/fullscreen'
import { usesTouchInput } from '../lib/inputDevice'
const mobile = usesTouchInput()

defineProps<{ attempt: number; activityId: string; status: string }>()
defineEmits<{ cancel: [] }>()
</script>

<template>
  <section
    class="connection-screen"
    :class="{ retrying: attempt > 0 }"
    role="dialog"
    aria-modal="true"
    :aria-label="attempt ? '正在重新连接' : '正在连接'"
  >
    <div v-if="attempt" class="lost">
      <p>远程会话已中断，正在尝试恢复连接。</p>
      <p>会话编号：</p>
      <p class="activity">{{ activityId }}</p>
    </div>
    <div v-if="attempt" class="spinner" aria-hidden="true"></div>
    <div v-else class="windows-mark" aria-hidden="true">
      <i></i><i></i><i></i><i></i>
    </div>
    <div class="connection-status" role="status" aria-live="polite">
      <p v-if="attempt">正在重连 · {{ attempt }}</p>
      <p>{{ status || '正在连接远程设备…' }}</p>
      <small v-if="mobile && !attempt && !appFullscreen && !fullscreen" class="fullscreen-tip">轻触画面进入全屏</small>
    </div>
    <button
      type="button"
      class="cancel-connection"
      :aria-label="attempt ? '取消重连' : '取消连接'"
      @click="$emit('cancel')"
    >
      <X :stroke-width="2" />
    </button>
  </section>
</template>

<style scoped>
.connection-screen {
  --unit: clamp(1px, 0.27778vw, 1.22px);
  position: absolute;
  inset: env(safe-area-inset-top) 0 0;
  z-index: 20;
  isolation: isolate;
  overflow: hidden;
  text-align: center;
  color: #e2eaf1;
  font-family: 'Segoe UI', Roboto, Arial, sans-serif;
  font-size: calc(14 * var(--unit));
  line-height: 1.16;
  letter-spacing: 0;
  background: #05204c;
  animation: enter 0.36s cubic-bezier(0.18, 0.7, 0.24, 1) both;
}
/* Layered light and shadow, independent of screen size or status text. */
.connection-screen::before {
  content: '';
  position: absolute;
  inset: -3%;
  z-index: -1;
  background:
    radial-gradient(
      ellipse 40% 22% at 99% 39%,
      #74869c 0%,
      #62819dba 20%,
      #4f7a9890 37%,
      transparent 70%
    ),
    radial-gradient(
      ellipse 27% 18% at 77% 58%,
      #021d43 3%,
      #031e4899 42%,
      transparent 78%
    ),
    radial-gradient(ellipse 30% 17% at 100% 97%, #2d4b73 0%, transparent 77%),
    radial-gradient(
      ellipse 57% 28% at 9% 90%,
      #6c757e 3%,
      #686a7d 23%,
      #55647c9e 54%,
      transparent 83%
    ),
    radial-gradient(
      ellipse 25% 19% at 34% 78%,
      #6f8393 3%,
      #567e95a6 35%,
      transparent 75%
    ),
    radial-gradient(ellipse 38% 27% at 34% 60%, #385e83 0%, transparent 58%),
    radial-gradient(ellipse 42% 27% at 85% 42%, #10466a 0%, transparent 60%),
    linear-gradient(
      149deg,
      transparent 17%,
      #185788ab 28%,
      #0d568f 34%,
      #0d6094 45%,
      transparent 61%
    ),
    linear-gradient(
      113deg,
      #072452 15%,
      #155484 31%,
      #3e6685 46%,
      #073a68 58%,
      #062855 62%,
      transparent 75%
    ),
    linear-gradient(
      175deg,
      #02142f 3%,
      #012347 13%,
      #125d88 27%,
      #1e6a92 41%,
      #083d79 53%,
      #012559 63%,
      #021d46 74%,
      #062450
    );
  filter: blur(clamp(12px, 3.8vw, 32px));
}
.connection-screen::after {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  background:
    radial-gradient(
      ellipse 115% 35% at 15% 0%,
      #021735 0%,
      #022146 31%,
      #022247be 50%,
      transparent 85%
    ),
    linear-gradient(#011630b0, transparent 20%);
}
.retrying {
  animation: none;
}
.windows-mark,
.spinner,
.cancel-connection,
.lost,
.connection-status {
  position: absolute;
  left: 50%;
  transform: translate(-50%, -50%);
}
.windows-mark {
  top: 48.25%;
  width: calc(45 * var(--unit));
  aspect-ratio: 1;
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 5.8%;
  border-radius: 4%;
  overflow: hidden;
  filter: drop-shadow(0 0 4px #0090e94a);
}
.windows-mark i {
  border-radius: 3%;
}
.windows-mark i:nth-child(1) {
  background: linear-gradient(140deg, #55d5ff, #179eeb);
}
.windows-mark i:nth-child(2) {
  background: linear-gradient(135deg, #21aff2, #0084d7);
}
.windows-mark i:nth-child(3) {
  background: linear-gradient(135deg, #19a7ed, #007ad6);
}
.windows-mark i:nth-child(4) {
  background: linear-gradient(135deg, #0089df, #006ece);
}
.lost {
  top: 32.95%;
  width: 100%;
  font-size: min(4.85vw, 21px);
  line-height: 1.17;
  letter-spacing: 0;
}
.activity {
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
  font-size: min(4.82vw, 21px);
  letter-spacing: -0.008em;
}
.spinner {
  top: 50%;
  width: calc(40 * var(--unit));
  aspect-ratio: 1;
  border-radius: 50%;
  background: conic-gradient(
    from -96deg,
    #51a3f4 0 37%,
    transparent 37.3% 100%
  );
  mask: radial-gradient(farthest-side, transparent 77%, black 80%);
  animation: rotate 0.95s linear infinite;
}
.connection-status {
  top: 56.55%;
  transform: translate(-50%, -0.58em);
  width: 100%;
  display: grid;
  gap: calc(12 * var(--unit));
}
.fullscreen-tip {
  display: none;
}
@media (pointer: coarse) {
  .fullscreen-tip {
    display: block;
    color: #c4dae9;
    font-size: 12px;
  }
}
.cancel-connection {
  width: calc(50 * var(--unit));
  aspect-ratio: 1;
  border-radius: 50%;
  display: grid;
  place-items: center;
  bottom: calc(env(safe-area-inset-bottom) + 15 * var(--unit));
  transform: translateX(-50%);
  background: rgba(26, 29, 33, 0.9);
  color: #e9edf1;
  touch-action: manipulation;
}
.cancel-connection svg {
  width: 46%;
  height: 46%;
}
.cancel-connection:active {
  background: #383f48;
}
@keyframes enter {
  0% {
    transform: translateX(100%);
    border-radius: 0 0 46px 46px;
  }
  73% {
    border-radius: 0 0 40px 40px;
  }
  100% {
    transform: translateX(0);
    border-radius: 0;
  }
}
@keyframes rotate {
  to {
    transform: translate(-50%, -50%) rotate(1turn);
  }
}
@media (max-height: 680px) {
  .lost {
    top: 28%;
  }
  .spinner,
  .windows-mark {
    top: 48%;
  }
  .connection-status {
    top: 56.5%;
  }
}
@media (max-height: 525px) {
  .connection-screen {
    --unit: 1px;
  }
  .lost {
    top: 23%;
    font-size: min(4.8vw, 4.3dvh, 17px);
  }
  .activity {
    font-size: inherit;
  }
  .spinner {
    top: 46%;
    width: min(35px, 10dvh);
  }
  .windows-mark {
    top: 42%;
    width: min(44px, 12dvh);
  }
  .connection-status {
    top: 57%;
    gap: 2dvh;
    font-size: min(4.1dvh, 14px);
  }
  .cancel-connection {
    bottom: calc(2.5dvh + env(safe-area-inset-bottom));
    width: min(47px, 14dvh);
  }
}
@media (prefers-reduced-motion: reduce) {
  .connection-screen {
    animation: none;
  }
  .spinner {
    animation-duration: 2.4s;
  }
}
</style>
