<template>
  <svg class="td-art" viewBox="0 0 490 320" aria-hidden="true" fill="none">
    <defs>
      <linearGradient id="td-top" x2=".8" y2=".85">
        <stop stop-color="#fff"/><stop offset="1" stop-color="#a5ceff"/>
      </linearGradient>
      <linearGradient id="td-face" x1="0" y1=".85" x2=".9" y2="0">
        <stop stop-color="#2365fa"/><stop offset="1" stop-color="#73b6ff"/>
      </linearGradient>
      <g id="td-node">
        <path d="M0 0 102 51 0 102-102 51Z" fill="url(#td-top)" stroke="white" stroke-width="1.5"/>
        <path d="m-102 51 102 51v26L-102 77Z" fill="url(#td-face)"/>
        <path d="m102 51-102 51v26L102 77Z" fill="#0746bb"/>
        <path d="m-88 71 31 15m6 3 8 4" stroke="#edf6ff" stroke-width="4"/>
        <path d="m71 80 6-3m5-2 6-3" stroke="#65f8ff" stroke-width="5"/>
      </g>
    </defs>
    <g stroke="currentColor" stroke-width="1.3">
      <path d="m1 155 245 122 241-120M35 86l401 201M33 247 436 46" opacity=".22"/>
      <path d="m47 112 149 75-111 55m377-129-172 86 109 55m-236-122-71-35 120-60 65 32" stroke-dasharray="5 5"/>
      <path d="m91 185 162 81 158-79-163-81Z" fill="currentColor" opacity=".10"/>
    </g>
    <use href="#td-node" x="247" y="119"/>
    <use href="#td-node" x="247" y="80"/>
    <use href="#td-node" x="247" y="41"/>
    <path d="m247 65 54 27-54 27-54-27Z" fill="#0755db"/>
    <path d="m247 77 30 15-30 15-30-15Z" fill="#8cd5ff"/>
    <path d="m230 92 17-9 17 9-17 9Z" fill="white"/>
    <g v-for="(position, i) of ['translate(49 96)', 'translate(442 100)', 'translate(95 216)', 'translate(391 230)']"
       :key="position" :transform="position">
      <path d="m0-12 23 12L0 12-23 0Z" :fill="i % 2 ? '#77b6ff' : '#a7dcff'"/>
      <path d="M-23 0 0 12v22L-23 22Z" fill="#428fff"/>
      <path d="M23 0 0 12v22l23-12Z" fill="#0052d9"/>
    </g>
  </svg>
</template>
