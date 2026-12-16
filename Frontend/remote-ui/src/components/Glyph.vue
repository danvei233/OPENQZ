<script setup lang="ts">
import { Icon } from '@iconify/vue'
import icons from '../lib/glyphs.json'
defineProps<{ name: string; size?: number }>()
</script>
<template>
  <svg
    v-if="name === 'win' || name === 'start'"
    :width="size || 24"
    :height="size || 24"
    viewBox="0 0 24 24"
    fill="currentColor"
    aria-hidden="true"
  >
    <path
      v-if="name === 'win'"
      d="M0 0h11.3v11.3H0zM12.7 0H24v11.3H12.7zM0 12.7h11.3V24H0zM12.7 12.7H24V24H12.7z"
    />
    <path
      v-else
      d="M0 3.4 9.5 2v9.4H0zm10.6-1.55L24 0v11.4H10.6zM0 12.5h9.5V22L0 20.6zm10.6 0H24V24l-13.4-1.85z"
    />
  </svg>
  <svg
    v-else-if="name === 'keyboard'"
    viewBox="0 0 30 22"
    :width="size || 28"
    fill="currentColor"
  >
    <path
      fill-rule="evenodd"
      :d="
        'M1 1h28v20H1Z' +
        Array.from(
          { length: 12 },
          (_, i) =>
            'M' +
            (4 + (i % 6) * 4) +
            ' ' +
            (5 + Math.floor(i / 6) * 5) +
            'h2v2.3h-2Z',
        ).join('') +
        'M9 15h12v2H9Z'
      "
    />
  </svg>
  <svg
    v-else-if="name === 'folder' || name === 'explorer'"
    viewBox="0 0 32 32"
    :width="size || 17"
    :height="size || 17"
  >
    <path fill="#e79f23" d="M1 6q0-2 2-2h9l4 3h13q2 0 2 2v17H1z" />
    <path fill="#ffdc76" d="M1 8h29v19H1z" />
    <path fill="#fff8dd" d="M3 9h26v10H3z" />
    <path fill="#ffc73b" d="M1 11h15l3-2h12v17q0 2-2 2H3q-2 0-2-2z" />
    <path fill="#ffe28c" d="M1 11h15l3-2h12v3H1z" />
    <path
      v-if="name === 'explorer'"
      fill="#0971bb"
      d="M2 20h28v6H2zM9 23h14v5H9z"
    />
    <path v-if="name === 'explorer'" fill="#77c8f5" d="M11 21h10v2H11z" />
  </svg>
  <svg v-else-if="name === 'drive'" :width="size || 17" viewBox="0 0 20 20">
    <path fill="#d2d4d5" d="m0 11 11-5 9 2-11 6z" />
    <path fill="#838589" d="M9 14 20 8v3L9 17z" />
    <path fill="#343438" d="m0 11 9 3v3l-9-3z" />
    <path fill="#9efd52" d="M6 14h2v1H6z" />
  </svg>
  <svg v-else-if="name === 'pc'" :width="size || 17" viewBox="0 0 32 32">
    <path fill="#afbec6" d="M12 21h9v6h5v2H6v-2h6z" />
    <rect x="1" y="3" width="30" height="21" rx="1" fill="#475563" />
    <path fill="#068ada" d="M2.5 4.5h27v17h-27z" />
    <path fill="#53d8ff" d="M2.5 4.5h27L2.5 20z" />
    <path fill="#dae8f0" d="M2 22h28v2H2z" />
  </svg>
  <svg v-else-if="name === 'bin'" :width="size || 32" viewBox="0 0 32 32">
    <path d="M4 4h24l-3 25Q16 32 7 29Z" fill="#f2fcff" stroke="#93b0bc" />
    <ellipse cx="16" cy="4" rx="12" ry="2.6" fill="#cedae2" stroke="#fff" />
    <text x="7" y="24" font-size="19" fill="#0697da">♻</text>
  </svg>
  <Icon
    v-else
    :icon="icons[name as keyof typeof icons] || icons.document"
    :width="size || 17"
    :height="size || 17"
  />
</template>
