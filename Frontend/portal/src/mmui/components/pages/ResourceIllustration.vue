<template>
  <svg class="scene" :data-scene="kind" viewBox="0 0 480 290" fill="none" aria-hidden="true">
    <defs>
      <linearGradient id="res-ice" x2=".86" y2="1">
        <stop stop-color="white" />
        <stop offset=".45" stop-color="#f3f8ff" stop-opacity=".92" />
        <stop offset=".84" stop-color="#b7d3ff" stop-opacity=".8" />
        <stop offset="1" stop-color="#fafcff" />
      </linearGradient>
      <linearGradient id="res-wall">
        <stop stop-color="#bccbff" />
        <stop offset=".08" stop-color="#fafcff" />
        <stop offset=".32" stop-color="#e3eeff" />
        <stop offset=".62" stop-color="#abbffc" />
        <stop offset=".86" stop-color="#7da4ff" />
        <stop offset="1" stop-color="#e9f8ff" />
      </linearGradient>
      <linearGradient id="res-blue" x1=".11" y1="0" x2=".81" y2="1">
        <stop stop-color="#91e8ff" />
        <stop offset=".3" stop-color="#4f9fff" />
        <stop offset=".62" stop-color="#1958ff" />
        <stop offset=".86" stop-color="#4635db" />
        <stop offset="1" stop-color="#927aff" />
      </linearGradient>
      <linearGradient id="res-bevel">
        <stop stop-color="#3544da" />
        <stop offset=".33" stop-color="#4593ff" />
        <stop offset=".56" stop-color="#9feaff" />
        <stop offset=".71" stop-color="#325eff" />
        <stop offset="1" stop-color="#3320b5" />
      </linearGradient>
      <linearGradient id="res-shine" x2="1" y2=".4">
        <stop stop-color="#fff" stop-opacity=".08" />
        <stop offset=".29" stop-color="#fff" stop-opacity=".5" />
        <stop offset=".3" stop-color="#fff" stop-opacity=".05" />
        <stop offset=".66" stop-color="#fff" stop-opacity="0" />
        <stop offset=".67" stop-color="#fff" stop-opacity=".45" />
        <stop offset="1" stop-color="#fff" stop-opacity=".04" />
      </linearGradient>
      <radialGradient id="res-shadow">
        <stop stop-color="#264ade" stop-opacity=".52" />
        <stop offset="1" stop-color="#568afe" stop-opacity="0" />
      </radialGradient>
      <!-- Shared acrylic enclosure; its front plane slopes 1:4. -->
      <path id="res-case" d="M154 119Q154 111 164 106L202 88Q210 84 221 87L319 111Q330 114 330 123V178Q330 186 322 190L284 209Q275 214 262 211L165 187Q154 184 154 174Z" />
      <g id="res-box" stroke="#fff" stroke-width="1.7">
        <use href="#res-case" y="6" fill="url(#res-bevel)" stroke-opacity=".44" />
        <use href="#res-case" fill="url(#res-wall)" />
        <path d="M155 114Q155 108 165 105L202 87Q210 83 221 86L321 111Q334 115 323 121L284 140Q275 145 262 142L164 118Q155 116 155 114Z" fill="url(#res-ice)" />
        <path d="M157 119Q159 122 167 124L260 147Q269 149 269 157V203Q269 210 261 208L166 184Q157 182 157 174Z" fill="url(#res-ice)" />
        <path d="M277 146L326 122V177Q326 184 320 187L277 208Z" fill="#7c9df7" opacity=".36" />
        <path d="M273 148V207" stroke-width="4" opacity=".65" />
        <use href="#res-case" fill="url(#res-shine)" opacity=".65" />
      </g>
      <path id="res-cloud" d="M-40 28C-72 25-71-18-40-19Q-33-34-15-30C2-58 43-39 38-10C69-5 66 33 38 36Z" />
      <g id="res-cloud-3d" stroke="white" stroke-width="1.6">
        <use href="#res-cloud" x="10" y="-5" fill="url(#res-bevel)" />
        <use href="#res-cloud" fill="url(#res-blue)" />
        <use href="#res-cloud" fill="url(#res-shine)" />
        <path d="M-57-5Q-50-16-38-15Q-29-31-14-25Q-2-45 20-33" stroke-linecap="round" />
      </g>
      <g id="res-drive" stroke="#fff" stroke-width="1.3">
        <path d="M-30 0V18A30 11 0 0 0 30 18V0Z" fill="url(#res-wall)" />
        <path d="M-30 12A30 11 0 0 0 30 12" stroke="url(#res-bevel)" stroke-width="3" />
        <ellipse rx="30" ry="11" fill="url(#res-ice)" />
        <ellipse rx="12" ry="4.5" fill="url(#res-blue)" />
        <path d="M13 14l8-2" stroke="#2865fa" stroke-width="3" stroke-linecap="round" />
      </g>
      <g id="res-database">
        <ellipse cy="66" rx="48" ry="15" fill="url(#res-shadow)" />
        <use href="#res-drive" y="38" />
        <use href="#res-drive" y="19" />
        <use href="#res-drive" />
      </g>
      <g id="res-globe" stroke="#ecffff" stroke-width="1.4">
        <circle r="42" fill="url(#res-ball)" />
        <ellipse rx="20" ry="42" />
        <path d="M-36-21C-26-10 26-10 36-21M-42 0C-34 13 34 13 42 0M-34 25Q0 39 34 25M0-42V42" />
        <circle r="40" fill="url(#res-shine)" stroke-opacity=".5" />
      </g>
      <g id="res-cube" stroke="#fff" stroke-width=".9">
        <path d="M0-13 13-7 0-1-13-7Z" fill="url(#res-ice)" />
        <path d="M-13-7 0-1V14L-13 8Z" fill="url(#res-wall)" />
        <path d="M13-7 0-1V14L13 8Z" fill="url(#res-blue)" />
      </g>
      <radialGradient id="res-ball" fx=".32" fy=".18">
        <stop stop-color="#fff" />
        <stop offset=".28" stop-color="#88c7ff" />
        <stop offset=".73" stop-color="#2257ff" />
        <stop offset=".92" stop-color="#6045e5" />
        <stop offset="1" stop-color="#b6deff" />
      </radialGradient>
    </defs>

    <ellipse cx="245" cy="247" rx="201" ry="43" fill="url(#res-shadow)" opacity=".6" />
    <g stroke="white" stroke-width="1.5">
      <ellipse cx="240" cy="217" rx="196" ry="60" opacity=".52" />
      <path d="M96 213v15a144 42 0 0 0 288 0v-15Z" fill="url(#res-wall)" />
      <ellipse cx="240" cy="213" rx="144" ry="42" fill="url(#res-ice)" />
      <ellipse cx="240" cy="213" rx="128" ry="35" stroke="#a9c6ff" />
      <path d="M125 206v8a115 33 0 0 0 230 0v-8Z" fill="url(#res-bevel)" opacity=".8" />
      <ellipse cx="240" cy="206" rx="115" ry="33" fill="url(#res-ice)" />
      <ellipse cx="240" cy="207" rx="106" ry="31" fill="url(#res-shadow)" stroke="none" />
    </g>
    <g class="satellites" opacity=".75">
      <use href="#res-cube" transform="translate(119 38) scale(.58)" />
      <use href="#res-cube" transform="translate(436 99) scale(.76)" />
      <use href="#res-cube" transform="translate(52 211) scale(.64)" />
      <circle cx="142" cy="256" r="4" fill="url(#res-ball)" />
      <circle cx="361" cy="225" r="4" fill="url(#res-ball)" />
    </g>
    <g v-if="kind === 'snapshot'">
      <g class="satellites">
        <g transform="matrix(1 .24 0 1 71 102)" stroke="white" stroke-width="2">
          <rect width="58" height="59" rx="9" fill="url(#res-blue)" />
          <rect x="-4" y="2" width="58" height="59" rx="9" fill="url(#res-shine)" />
          <circle cx="26" cy="31" r="18" />
          <path d="M26 18V31L36 36" stroke-linecap="round" stroke-width="3" />
        </g>
        <g transform="matrix(1 .25 0 1 324 26)">
          <rect width="78" height="81" rx="7" fill="url(#res-ice)" stroke="#fff" stroke-width="2" />
          <path d="M12 15H66" stroke="#75a1fe" stroke-width="5" stroke-linecap="round" />
          <g v-for="n in 3" :key="n" :transform="`translate(16 ${15+n*17})`">
            <circle r="4" fill="url(#res-blue)" />
            <path d="M12 0H48" stroke="#a6bffb" stroke-width="3" stroke-linecap="round" />
          </g>
        </g>
        <use href="#res-database" transform="translate(401 151) scale(.78)" />
      </g>
      <use href="#res-box" />
      <g class="lift">
        <use href="#res-cloud-3d" transform="translate(232 71) skewY(6)" />
      </g>
      <g transform="matrix(.95 .23 0 1 211 163)" stroke="white">
        <g class="lens">
          <circle r="32" fill="url(#res-bevel)" />
          <circle cx="-8" cy="5" r="32" fill="url(#res-wall)" stroke-width="2" />
          <circle cx="-8" cy="5" r="26" fill="#142979" />
          <circle cx="-8" cy="5" r="20" fill="url(#res-ball)" stroke="#619cff" />
          <circle cx="-8" cy="5" r="12" fill="#13195c" stroke="#63bbff" />
          <ellipse cx="-14" cy="-3" rx="5" ry="4" fill="white" />
          <circle cx="-8" cy="5" r="20" class="flash" fill="white" />
        </g>
        <rect x="38" y="-16" width="13" height="9" rx="2" fill="url(#res-blue)" />
        <circle cx="45" cy="17" r="4" fill="#51dafe" />
      </g>
    </g>
    <g v-else-if="kind === 'backup'">
      <g class="satellites">
        <g transform="translate(99 139) skewY(10)" stroke="white" stroke-width="2">
          <rect x="-33" y="-36" width="66" height="72" rx="10" fill="url(#res-ice)" />
          <path d="M0-26Q11-17 22-18V-9Q22 17 0 27Q-22 17-22-9V-18Q-11-17 0-26Z" fill="url(#res-blue)" />
          <path d="M-10 0-3 8 11-8" stroke-width="4" stroke-linecap="round" stroke-linejoin="round" />
        </g>
        <use href="#res-database" transform="translate(389 151)" />
        <g transform="translate(358 53) skewY(14)" stroke="white" stroke-width="2">
          <rect width="62" height="65" rx="9" fill="url(#res-ice)" />
          <path d="M15 11H38L49 22V54H15Z" fill="url(#res-blue)" />
          <path d="M37 11V23H49M22 32H41M22 40H36" />
        </g>
      </g>
      <use href="#res-box" />
      <path d="M182 110 213 96 305 119 274 133Z" fill="#315bd9" />
      <g class="files" transform="translate(198 75) skewY(14)" stroke="#fff" stroke-width="1.5">
        <path d="M1 33V-4Q1-9 6-9H32L40-3H83Q89-3 87 3L82 34Z" fill="url(#res-bevel)" />
        <rect x="-3" y="0" width="80" height="30" rx="4" fill="url(#res-ice)" />
        <path d="M5 8H56M5 14H40" stroke="#7ba7fc" stroke-width="3" />
        <path d="M-5 35-12 11Q-13 6-7 6H19L25 12H65Q71 12 72 16L76 35Z" fill="url(#res-blue)" />
      </g>
      <g class="lift">
        <use href="#res-cloud-3d" transform="translate(252 48) scale(.77)" />
        <path class="upload" d="M244 88V36M229 51 244 36 259 51" stroke="white" stroke-width="6" stroke-linejoin="round" stroke-linecap="round" />
      </g>
      <g transform="translate(213 166) skewY(14)">
        <circle r="31" fill="url(#res-blue)" stroke="#fff" stroke-width="3" />
        <g class="spin" stroke="#fff" stroke-width="4" stroke-linecap="round" stroke-linejoin="round">
          <path d="M-18-3A18 18 0 0 1 14-11L16-8M16-18V-8H6M18 3A18 18 0 0 1-14 11L-16 8M-16 18V8H-6" />
        </g>
      </g>
      <path d="M288 157l26-13M288 171l26-13M288 185l26-13" stroke="#4877f5" stroke-width="6" stroke-linecap="round" />
    </g>
    <g v-else-if="kind === 'port'">
      <g class="satellites">
        <g transform="translate(298 23) skewY(14)" stroke="white" stroke-width="2">
          <rect width="112" height="57" rx="9" fill="url(#res-ice)" />
          <use href="#res-globe" transform="translate(28 28) scale(.43)" />
          <path d="M56 18H96M56 29H85M56 40H92" stroke="#709bff" stroke-width="4" stroke-linecap="round" />
        </g>
        <g transform="translate(25 63) scale(.67)">
          <use href="#res-box" transform="translate(-151 -9)" />
          <use href="#res-box" transform="translate(-151 -51)" />
          <use href="#res-box" transform="translate(-151 -93)" />
          <path d="M60 19 87 6 116 14 90 27Z" fill="url(#res-blue)" />
          <path d="M18 64l64 16M18 105l64 16M18 146l64 16" stroke="#4969ec" stroke-width="6" stroke-linecap="round" stroke-dasharray="43 12 2 7" />
        </g>
      </g>
      <ellipse cx="419" cy="211" rx="57" ry="19" fill="url(#res-shadow)" />
      <use href="#res-drive" transform="translate(419 194) scale(1.47 .72)" />
      <g class="lift">
        <use href="#res-globe" transform="translate(419 150) rotate(-10)" />
      </g>
      <g transform="translate(-61 -4) scale(1.24 1.04)">
        <use href="#res-box" />
        <use href="#res-cloud-3d" transform="matrix(.58 .14 -.32 .46 230 111)" />
        <g transform="translate(165 131) skewY(14)">
          <rect width="98" height="44" rx="5" fill="#617ee4" stroke="#fff" stroke-width="2" />
          <g v-for="n in 5" :key="n" :transform="`translate(${n*19-17} 10)`">
            <path d="M1 0H17V20H13V24H5V20H1Z" fill="#142558" stroke="#d2ebff" />
            <path d="M5 2H13" stroke="#dedfff" stroke-width="4" stroke-dasharray="1 2" />
            <rect x="2" y="-7" width="6" height="3" rx="1" fill="#72ffe3" class="led" :style="{animationDelay:`-${n*.39}s`}" />
          </g>
        </g>
      </g>
      <g stroke-linecap="round" stroke-linejoin="round" stroke-width="7">
        <defs><path id="res-route" d="M94 137 168 160M320 148 376 161" /></defs>
        <use href="#res-route" stroke="#f0fcff" stroke-width="10" />
        <use href="#res-route" stroke="url(#res-bevel)" />
        <use href="#res-route" class="packets" stroke="#c5ffff" stroke-width="3" stroke-dasharray="9 31" />
        <path d="M106 152 89 136 98 129M362 146 378 161 366 169" stroke="#467bff" stroke-width="5" />
      </g>
    </g>
    <g v-else-if="kind === 'strategy'">
      <g class="satellites">
        <g transform="translate(24 70) skewY(14)">
          <rect width="101" height="100" rx="9" fill="url(#res-ice)" stroke="white" stroke-width="2" />
          <g v-for="(color, index) in ['#19c99e', '#4786ff', '#ff6375']" :key="color" :transform="`translate(20 ${index*29+21})`">
            <circle r="10" :fill="color" />
            <path :d="['M-5 0-2 4 5-4', 'M-5 0H5M0-5V5', 'M-4-4 4 4M4-4-4 4'][index]" stroke="white" stroke-width="2.5" stroke-linecap="round" />
            <path d="M20-3H65" :stroke="color" stroke-width="3" stroke-linecap="round" />
            <path d="M20 5H52" stroke="#a8c2f5" stroke-width="3" stroke-linecap="round" />
          </g>
        </g>
        <g transform="translate(351 45) skewY(14)" stroke="white" stroke-width="2">
          <rect width="63" height="74" rx="9" fill="url(#res-ice)" />
          <path d="M20 33V21A12 12 0 1 1 44 21V33" stroke="#729eff" stroke-width="7" />
          <rect x="12" y="28" width="40" height="34" rx="5" fill="url(#res-blue)" />
          <path d="M32 43v8" stroke-width="4" />
          <circle cx="32" cy="42" r="3" fill="#fff" />
        </g>
        <use href="#res-cube" transform="translate(419 190) scale(1.5)" />
      </g>
      <use href="#res-box" />
      <g transform="translate(163 129) skewY(14)">
        <rect width="83" height="48" rx="4" fill="url(#res-blue)" stroke="#d6f2ff" stroke-width="2" />
        <path d="M0 16H83M0 32H83M25 0V16M58 0V16M12 16V32M43 16V32M72 16V32M25 32V48M58 32V48" stroke="#c4e4ff" stroke-width="1.6" />
        <rect x="89" y="7" width="10" height="5" rx="2" fill="#35b9ff" />
        <rect x="89" y="36" width="10" height="10" rx="3" fill="url(#res-blue)" />
      </g>
      <use href="#res-database" transform="translate(300 95) scale(.45)" />
      <g class="lift">
        <g transform="translate(216 74) skewY(12)" stroke="white" stroke-width="2">
          <defs><path id="res-shield" pathLength="400" d="M0-55Q21-38 50-34V-11Q50 34 0 62Q-50 34-50-11V-34Q-21-38 0-55Z" /></defs>
          <use href="#res-shield" x="14" y="-10" fill="url(#res-wall)" />
          <use href="#res-shield" fill="url(#res-ice)" />
          <use href="#res-shield" transform="scale(.85)" fill="url(#res-blue)" />
          <path d="M0-43V0H-39V-26Q-19-29 0-43ZM0 0H39Q36 27 0 49Z" fill="url(#res-ice)" />
          <use href="#res-shield" fill="url(#res-shine)" />
          <use href="#res-shield" class="scan" stroke-dasharray="64 336" stroke-width="4" />
        </g>
      </g>
    </g>
    <g v-else-if="kind === 'site'">
      <g class="satellites">
        <g transform="translate(33 81) skewY(12)">
          <rect width="73" height="57" rx="6" fill="url(#res-ice)" stroke="white" stroke-width="2" />
          <path d="M21 18 10 29 21 40M42 15 31 43M52 18 63 29 52 40" stroke="#4578fe" stroke-width="5" stroke-linejoin="round" />
        </g>
        <use href="#res-cloud-3d" transform="translate(415 160) scale(.58)" />
      </g>
      <g transform="translate(127 25) skewY(11)" stroke="#fff" stroke-width="2">
        <rect x="33" y="14" width="200" height="132" rx="10" fill="url(#res-blue)" />
        <rect x="18" y="-13" width="202" height="153" rx="10" fill="url(#res-wall)" />
        <rect width="206" height="156" rx="10" fill="url(#res-ice)" />
        <path d="M0 28V10Q0 0 10 0H196Q206 0 206 10V28Z" fill="url(#res-blue)" />
        <path d="M12 14h.1M22 14h.1M32 14h.1M130 14H191" stroke-width="5" stroke-linecap="round" />
        <defs>
          <g id="res-photo">
            <rect width="89" height="59" rx="6" fill="url(#res-wall)" />
            <path d="M2 44 24 20Q27 17 30 20L53 42 63 33Q66 30 69 33L87 49V53Q87 57 83 57H6Q2 57 2 53Z" fill="url(#res-blue)" stroke="none" />
            <circle cx="60" cy="17" r="8" fill="white" />
          </g>
        </defs>
        <path d="M118 48H178M118 61H193M118 74H164" stroke="#839ffc" stroke-width="5" stroke-linecap="round" />
        <rect x="115" y="89" width="78" height="54" rx="5" stroke="#849fff" stroke-dasharray="4 4" />
        <rect x="14" y="109" width="34" height="34" rx="5" fill="url(#res-wall)" />
        <path d="M23 118H39M31 118V135" stroke="#5274f9" stroke-width="4" />
        <rect x="56" y="109" width="47" height="34" rx="5" fill="url(#res-wall)" />
        <path d="M65 118H94V134H65Z" fill="url(#res-blue)" />
        <path d="M78 118V134M78 125H94" />
        <use href="#res-photo" x="14" y="39" />
        <g class="drag">
          <use href="#res-photo" transform="translate(78 74) scale(.84)" />
          <path d="M130 105 141 140 149 130 159 142 166 136 156 124 169 121Z" fill="#fff" stroke="#4570f9" stroke-linejoin="round" />
        </g>
      </g>
      <g class="lift">
        <use href="#res-globe" transform="translate(106 186) scale(.76)" />
        <use href="#res-database" transform="translate(354 184) scale(.88)" />
      </g>
    </g>
  </svg>
</template>

<script setup>
defineProps({ kind: { type: String, required: true } })
</script>

<style scoped>
.scene { display: block; width: 100%; height: 100%; }
.flash { opacity: 0; }
.mmui-theme-root[data-mmui-theme='dark'] .scene { opacity: .82; }

@media (prefers-reduced-motion: no-preference) {
  .satellites { animation: float 6s ease-in-out infinite; }
  .flash { animation: shutter 5s ease-out infinite; }
  .spin { animation: turn 9s linear infinite; }
  .upload, .files { animation: float 3.5s ease-in-out infinite; }
  .files { animation-delay: -.55s; }
  .packets { animation: flow 1.4s linear infinite; }
  .led { animation: blink 1.7s ease-in-out infinite; }
  .scan { animation: trace 4s ease-in-out infinite; }
  .drag { animation: place 6s ease-in-out infinite; }
}
@media (hover: hover) and (pointer: fine) and (prefers-reduced-motion: no-preference) {
  .scene, .lift, .lens { transition: transform .45s ease-out; }
  .scene:hover { transform: perspective(720px) rotateY(-8deg) rotateX(4deg); }
  .scene:hover .lift { transform: translateY(-7px); }
  .scene:hover .lens { transform: translate(-6px, 3px); }
}
@keyframes float { 50% { translate: 0 -5px; } }
@keyframes shutter { 0%, 44%, 54%, 100% { opacity: 0; } 46% { opacity: .82; } }
@keyframes turn { to { transform: rotate(360deg); } }
@keyframes flow { to { stroke-dashoffset: -40; } }
@keyframes blink { 50% { opacity: .26; } }
@keyframes trace { to { stroke-dashoffset: -400; } }
@keyframes place { 45%, 65% { transform: translate(38px, 17px); } }
</style>
