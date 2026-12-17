<template>
  <svg
    class="server" :class="{ live: running }" viewBox="260 50 1032 880" fill="none" aria-hidden="true"
    @pointermove="followPointer" @pointerleave="resetPointer" @pointercancel="resetPointer"
  >
    <defs>
      <linearGradient id="ice-edge" x2=".75" y2="1">
        <stop stop-color="#fff" />
        <stop offset=".38" stop-color="#ecfaff" />
        <stop offset=".71" stop-color="#a2d7ff" stop-opacity=".7" />
        <stop offset="1" stop-color="#fff" />
      </linearGradient>
      <linearGradient id="ice-sapphire" x1=".04" y1=".16" x2=".92" y2=".8">
        <stop stop-color="#84e4ff" />
        <stop offset=".22" stop-color="#278aff" />
        <stop offset=".49" stop-color="#1245ff" />
        <stop offset=".74" stop-color="#3122ce" />
        <stop offset="1" stop-color="#9370ff" />
      </linearGradient>
      <linearGradient id="ice-prism" x2=".87" y2=".5">
        <stop stop-color="#183aff" />
        <stop offset=".26" stop-color="#58bfff" />
        <stop offset=".53" stop-color="#144cff" />
        <stop offset=".76" stop-color="#3521d9" />
        <stop offset="1" stop-color="#735cfe" />
      </linearGradient>
      <linearGradient id="ice-reflection" x1=".05" x2=".98" y2=".28">
        <stop stop-color="white" stop-opacity="0" />
        <stop offset=".21" stop-color="white" stop-opacity=".54" />
        <stop offset=".215" stop-color="white" stop-opacity=".07" />
        <stop offset=".42" stop-color="white" stop-opacity=".03" />
        <stop offset=".435" stop-color="white" stop-opacity=".4" />
        <stop offset=".5" stop-color="white" stop-opacity=".03" />
        <stop offset=".64" stop-color="white" stop-opacity=".04" />
        <stop offset=".65" stop-color="white" stop-opacity=".58" />
        <stop offset="1" stop-color="white" stop-opacity="0" />
      </linearGradient>
      <radialGradient id="ice-aura">
        <stop stop-color="#5d68ff" stop-opacity=".45" />
        <stop offset=".61" stop-color="#7f9bff" stop-opacity=".23" />
        <stop offset="1" stop-color="#a5c5ff" stop-opacity="0" />
      </radialGradient>
      <radialGradient id="ice-caustic">
        <stop stop-color="#fff" />
        <stop offset=".29" stop-color="#ddfaff" />
        <stop offset=".64" stop-color="#8cbdff" stop-opacity=".6" />
        <stop offset="1" stop-color="#756dff" stop-opacity="0" />
      </radialGradient>
      <filter id="ice-soft" x="-50%" y="-80%" width="200%" height="260%" color-interpolation-filters="sRGB">
        <feGaussianBlur stdDeviation="9" />
      </filter>
      <linearGradient id="ice-foot">
        <stop stop-color="#c6dbff" />
        <stop offset=".047" stop-color="#fff" />
        <stop offset=".2" stop-color="#e1ecff" stop-opacity=".8" />
        <stop offset=".45" stop-color="#e9eaff" stop-opacity=".67" />
        <stop offset=".77" stop-color="#939ef7" stop-opacity=".57" />
        <stop offset=".94" stop-color="#c5daff" stop-opacity=".7" />
        <stop offset="1" stop-color="white" />
      </linearGradient>
      <linearGradient id="ice-plinth">
        <stop stop-color="#6b73ff" />
        <stop offset=".06" stop-color="#546aff" />
        <stop offset=".14" stop-color="#a6d7ff" />
        <stop offset=".32" stop-color="#478aff" />
        <stop offset=".6" stop-color="#1437e9" />
        <stop offset=".8" stop-color="#4324e0" />
        <stop offset=".93" stop-color="#8669ff" />
        <stop offset="1" stop-color="#c8eaff" />
      </linearGradient>
      <radialGradient id="ice-ring" cx=".58" cy=".45" r=".56">
        <stop stop-color="#5269f9" />
        <stop offset=".64" stop-color="#99baff" stop-opacity=".85" />
        <stop offset=".86" stop-color="#e4edff" stop-opacity=".84" />
        <stop offset="1" stop-color="#fafbff" stop-opacity=".7" />
      </radialGradient>
      <path id="ice-base-wall" d="M367 771V824A402 64 0 0 0 1171 824V771A402 66 0 0 1 367 771Z" />
      <path id="ice-inner-wall" d="M483 705V754A286 49 0 0 0 1055 754V705A286 50 0 0 1 483 705Z" />
    </defs>

    <!-- The broad reflection fades into the card, leaving the contours transparent. -->
    <ellipse class="atmosphere" cx="779" cy="470" rx="514" ry="420" fill="url(#ice-aura)" />
    <ellipse cx="827" cy="846" rx="462" ry="87" fill="url(#ice-aura)" />
    <g stroke-width="3">
      <ellipse cx="769" cy="837" rx="404" ry="65" fill="url(#ice-aura)" />
      <use href="#ice-base-wall" fill="url(#ice-foot)" stroke="url(#ice-edge)" />
      <use href="#ice-base-wall" fill="url(#ice-reflection)" />
      <path d="M367 824A402 64 0 0 0 1171 824" stroke="#6578ee" opacity=".55" stroke-width="2" />
      <path d="M368 815A401 64 0 0 0 1170 815" stroke="white" opacity=".75" stroke-width="2" />
      <ellipse cx="769" cy="771" rx="402" ry="66" fill="url(#ice-ring)" stroke="white" />
      <ellipse cx="769" cy="766" rx="315" ry="50" fill="#5f59ec" opacity=".28" filter="url(#ice-soft)" />
      <use href="#ice-inner-wall" fill="url(#ice-foot)" stroke="white" />
      <path d="M505 705V750A264 45 0 0 0 1033 750V705A264 45 0 0 0 505 705Z" fill="url(#ice-plinth)" />
      <use href="#ice-inner-wall" fill="url(#ice-reflection)" />
      <ellipse cx="769" cy="705" rx="286" ry="50" fill="url(#ice-foot)" stroke="url(#ice-edge)" />
      <path d="M483 705A286 50 0 0 0 1055 705" stroke="#f2ffff" />
      <ellipse cx="771" cy="695" rx="211" ry="35" fill="url(#ice-ring)" stroke="url(#ice-edge)" />
      <ellipse cx="775" cy="694" rx="173" ry="43" fill="url(#ice-caustic)" />
    </g>
    <defs>
      <radialGradient id="ice-globe" cy=".54" r=".54" fx=".68" fy=".88">
        <stop stop-color="#92acff" stop-opacity=".36" />
        <stop offset=".4" stop-color="#fff" stop-opacity=".06" />
        <stop offset=".78" stop-color="#c7dfff" stop-opacity=".16" />
        <stop offset=".96" stop-color="#acbcff" stop-opacity=".39" />
        <stop offset="1" stop-color="#e9f8ff" stop-opacity=".6" />
      </radialGradient>
      <radialGradient id="ice-rim" r=".505">
        <stop offset=".87" stop-color="#fff" stop-opacity="0" />
        <stop offset=".948" stop-color="#fdfeff" stop-opacity=".65" />
        <stop offset=".96" stop-color="#a3baff" stop-opacity=".3" />
        <stop offset=".98" stop-color="white" stop-opacity=".41" />
        <stop offset="1" stop-color="white" />
      </radialGradient>
      <linearGradient id="ice-window" x1=".15" y1=".18" x2=".84" y2=".74">
        <stop stop-color="#fff" stop-opacity=".96" />
        <stop offset=".36" stop-color="#f5fcff" stop-opacity=".48" />
        <stop offset="1" stop-color="#f1fbff" stop-opacity=".06" />
      </linearGradient>
      <radialGradient id="ice-glint" cx=".48" cy=".18" r=".54">
        <stop stop-color="white" />
        <stop offset="1" stop-color="white" stop-opacity="0" />
      </radialGradient>
      <radialGradient id="ice-pearl" cx=".6" cy=".5" r=".55" fx=".77" fy=".32">
        <stop stop-color="#5797ff" />
        <stop offset=".49" stop-color="#2c39ef" />
        <stop offset=".76" stop-color="#877cff" />
        <stop offset="1" stop-color="#f4fcff" />
      </radialGradient>
      <g id="ice-satellite">
        <circle r="26" fill="url(#ice-pearl)" stroke="#fff" stroke-width="2.5" />
        <circle r="25" fill="url(#ice-window)" opacity=".65" />
        <ellipse cx="-7" cy="-13" rx="8" ry="4" transform="rotate(-16)" fill="white" />
      </g>
      <path id="ice-orbit" d="M434 0A434 133 0 0 1 -434 0" />
      <clipPath id="ice-shell"><ellipse cx="777" cy="406" rx="302" ry="286" /></clipPath>
      <radialGradient id="ice-flash">
        <stop stop-color="white" stop-opacity=".88" />
        <stop offset="1" stop-color="white" stop-opacity="0" />
      </radialGradient>
    </defs>

    <!-- The far half of the orbit is refracted through the glass. -->
    <g class="orbit" stroke-linecap="round">
      <use href="#ice-orbit" transform="rotate(180)" stroke="#8b94ff" stroke-width="7" opacity=".41" />
      <use href="#ice-orbit" transform="rotate(180)" stroke="white" stroke-width="3.6" />
    </g>
    <ellipse cx="777" cy="406" rx="302" ry="286" fill="url(#ice-globe)" stroke="#bacdff" stroke-width="2" />
    <path d="M480 357C513 178 731 53 928 159C827 166 588 265 480 357Z" fill="url(#ice-window)" />
    <path d="M480 357C604 254 841 159 928 159" stroke="white" opacity=".6" stroke-width="2" />
    <path d="M528 256Q639 98 846 130Q665 103 589 263Z" fill="url(#ice-glint)" />
    <path d="M982 610Q910 689 767 693Q613 684 553 590Q746 709 982 610Z" fill="url(#ice-window)" opacity=".33" />
    <ellipse cx="777" cy="406" rx="302" ry="286" fill="url(#ice-rim)" stroke="url(#ice-edge)" stroke-width="3" />
    <ellipse cx="789" cy="686" rx="123" ry="15" fill="url(#ice-caustic)" />
    <defs>
      <linearGradient id="ice-chassis">
        <stop stop-color="white" />
        <stop offset=".065" stop-color="#f0f6ff" stop-opacity=".89" />
        <stop offset=".38" stop-color="#e2eaff" stop-opacity=".71" />
        <stop offset=".54" stop-color="#d2deff" stop-opacity=".73" />
        <stop offset=".57" stop-color="#fff" stop-opacity=".98" />
        <stop offset=".608" stop-color="#cdd6ff" stop-opacity=".49" />
        <stop offset=".75" stop-color="#7bafff" stop-opacity=".09" />
        <stop offset=".93" stop-color="#99b4ff" stop-opacity=".22" />
        <stop offset="1" stop-color="#f4faff" stop-opacity=".8" />
      </linearGradient>
      <linearGradient id="ice-lid" x1=".14" x2=".88" y2=".55">
        <stop stop-color="white" />
        <stop offset=".38" stop-color="#f5f9ff" stop-opacity=".91" />
        <stop offset=".7" stop-color="#dae6ff" stop-opacity=".65" />
        <stop offset="1" stop-color="#f1f5ff" stop-opacity=".82" />
      </linearGradient>
      <linearGradient id="ice-slot" x2=".95" y2=".4">
        <stop stop-color="#63bbff" />
        <stop offset=".5" stop-color="#1260ff" />
        <stop offset=".8" stop-color="#302af6" />
        <stop offset="1" stop-color="#776aff" />
      </linearGradient>
      <linearGradient id="ice-sheen" x1=".32" y1=".1" x2=".7" y2="1">
        <stop stop-color="#fff" stop-opacity=".72" />
        <stop offset=".47" stop-color="#fff" stop-opacity=".04" />
        <stop offset=".8" stop-color="#bfccff" stop-opacity=".12" />
        <stop offset="1" stop-color="#e0ffff" stop-opacity=".66" />
      </linearGradient>
      <path id="ice-lid-shape" d="M569 334 758 239Q780 228 804 237L986 310Q1004 317 987 327L834 417Q814 428 791 420L569 349Q551 343 569 334Z" />
      <path id="ice-body" d="M561 342V408Q561 420 574 425L791 497Q814 505 834 494L985 406Q995 400 995 389V318L987 327 834 417Q814 428 791 420L569 349Z" />
      <path id="ice-core" d="M825 415 982 324V386L825 477Z" />
      <g id="ice-server">
        <!-- Blue crystal sits inside both the top and the side of the clear case. -->
        <path d="M584 351 785 261 982 324 825 415 806 420Z" fill="url(#ice-prism)" opacity=".56" />
        <path d="M584 351 806 420V479L584 406Z" fill="url(#ice-sapphire)" opacity=".47" />
        <use href="#ice-core" fill="url(#ice-sapphire)" />
        <path d="M825 415 982 324 934 409 884 408Z" fill="#78cdff" opacity=".51" />
        <path d="M825 477 884 408 934 409Z" fill="#2512d4" opacity=".67" />
        <path d="M934 409 982 324V386Z" fill="#7f56ff" opacity=".88" />
        <use href="#ice-core" stroke="url(#ice-edge)" stroke-width="2.5" />
        <use href="#ice-body" fill="url(#ice-chassis)" stroke="url(#ice-edge)" stroke-width="2.5" />
        <use href="#ice-body" fill="url(#ice-reflection)" opacity=".58" />
        <path d="M564 405Q564 414 577 418L791 489Q813 497 834 485L985 397Q992 393 992 386" stroke="white" stroke-width="2" opacity=".9" />
        <use href="#ice-lid-shape" fill="url(#ice-lid)" stroke="white" stroke-width="3.8" />
        <use href="#ice-lid-shape" fill="url(#ice-reflection)" opacity=".82" />
        <use href="#ice-lid-shape" transform="translate(778 328) scale(.928 .91) translate(-778 -328)" stroke="white" stroke-width="2" opacity=".69" />
        <g transform="matrix(1 .315 0 1 589 388)">
          <rect width="108" height="18" rx="9" fill="url(#ice-slot)" stroke="#effdff" stroke-width="2" />
          <path d="M2 10Q2 2 10 2H98Q106 2 106 10" stroke="#0d4bda" opacity=".36" stroke-width="1.6" />
          <path d="M7 16H99" stroke="white" stroke-width="1.4" opacity=".5" />
        </g>
      </g>
      <path id="ice-leds" d="M733 440h.1M751 446h.1M769 452h.1" stroke-linecap="round" stroke-width="10" />
      <path id="ice-cloud" d="M714 344C680 337 690 288 724 293Q735 275 759 285C779 248 842 262 828 306C865 312 860 367 818 363Z" />
      <clipPath id="ice-cloud-cut"><use href="#ice-cloud" /></clipPath>
    </defs>
    <g class="stack">
      <use href="#ice-server" y="109" />
      <use href="#ice-leds" class="leds" y="109" stroke="white" />
      <use href="#ice-lid-shape" transform="translate(778 422) scale(.89 .97) translate(-778 -328)" fill="#3941ea" opacity=".64" filter="url(#ice-soft)" />
      <use href="#ice-lid-shape" transform="translate(778 425) scale(.78) translate(-778 -328)" fill="url(#ice-prism)" stroke="white" stroke-width="3" />
      <g class="upper">
        <use href="#ice-server" />
        <use href="#ice-leds" class="leds" stroke="white" />
        <!-- Cut faces under a clear bevel, with a narrow shadow on the lid. -->
        <use href="#ice-cloud" x="10" y="21" fill="#3844cc" opacity=".48" filter="url(#ice-soft)" />
        <use href="#ice-cloud" x="5" y="8" fill="url(#ice-prism)" stroke="url(#ice-edge)" stroke-width="5" />
        <g clip-path="url(#ice-cloud-cut)">
          <use href="#ice-cloud" fill="url(#ice-sapphire)" />
          <path d="M694 319 759 285 784 325 729 314Z" fill="#1e83ff" />
          <path d="M713 346 729 314 784 325Z" fill="#5fcaff" opacity=".68" />
          <path d="M710 346 784 325 830 367Z" fill="#2222da" opacity=".57" />
          <path d="M759 285 806 258 784 325Z" fill="#64acff" opacity=".68" />
          <path d="M784 325 828 306 865 340 830 367Z" fill="#5329de" opacity=".65" />
          <path d="M784 325 841 349 830 367Z" fill="#997dff" />
          <use href="#ice-cloud" fill="url(#ice-sheen)" opacity=".62" />
          <use href="#ice-cloud" fill="url(#ice-reflection)" opacity=".61" />
        </g>
        <use href="#ice-cloud" stroke="white" stroke-width="4" />
      </g>
    </g>

    <g clip-path="url(#ice-shell)" class="specular">
      <ellipse cx="655" cy="224" rx="193" ry="74" transform="rotate(-28 655 224)" fill="url(#ice-flash)" />
      <path d="M457 397L983 51 428 461ZM904 763 1166 281 982 684Z" fill="white" opacity=".4" />
    </g>
    <g class="orbit" stroke-linecap="round">
      <use href="#ice-orbit" stroke="#6166ff" stroke-width="7" opacity=".45" />
      <use href="#ice-orbit" stroke="#8096ff" stroke-width="13" opacity=".5" filter="url(#ice-soft)" />
      <use href="#ice-orbit" stroke="white" stroke-width="4" />
      <use href="#ice-orbit" class="spark" stroke="#dbffff" stroke-width="8" stroke-dasharray="72 1000" />
      <use href="#ice-satellite" x="-337" y="84" />
      <use href="#ice-satellite" transform="translate(365 72) scale(.67)" />
    </g>

    <defs>
      <linearGradient id="ice-pane" x1=".1" y1="0" x2=".76" y2="1">
        <stop stop-color="#f9fcff" stop-opacity=".85" />
        <stop offset=".44" stop-color="#adcfff" stop-opacity=".65" />
        <stop offset=".73" stop-color="#b4cfff" stop-opacity=".42" />
        <stop offset="1" stop-color="#f1fbff" stop-opacity=".85" />
      </linearGradient>
      <g id="ice-tile">
        <rect x="-68" y="-65" width="140" height="134" rx="24" fill="#629aff" opacity=".19" filter="url(#ice-soft)" />
        <rect x="-70" y="-67" width="140" height="134" rx="24" fill="url(#ice-pane)" stroke="url(#ice-edge)" stroke-width="4" />
        <rect x="-67" y="-65" width="140" height="134" rx="24" fill="url(#ice-window)" stroke="white" stroke-width="1.7" opacity=".7" />
      </g>
    </defs>
    <g class="tiles">
      <g transform="translate(393 392) rotate(14)">
        <use href="#ice-tile" />
        <g fill="url(#ice-slot)" stroke="#e6f6ff" stroke-width="1.2">
          <rect x="-34" y="6" width="17" height="29" rx="4" />
          <rect x="-8" y="-13" width="17" height="48" rx="4" />
          <rect x="18" y="-34" width="17" height="69" rx="4" />
        </g>
      </g>
      <g transform="translate(1056 173) rotate(13) scale(.91)">
        <use href="#ice-tile" />
        <path d="M-30-19-9-1-30 20M2 20H30" stroke="url(#ice-sapphire)" stroke-width="11" stroke-linecap="round" stroke-linejoin="round" />
      </g>
      <g transform="translate(1060 596) skewY(-7) rotate(-2)">
        <use href="#ice-tile" />
        <g fill="url(#ice-slot)" stroke="#fff" stroke-width="1.2" transform="skewY(4)">
          <path d="M-41 19-34 15-6 28Q0 31 6 28L34 15 41 19Q44 22 40 24L6 40Q0 43-6 40L-40 24Q-44 22-41 19Z" opacity=".65" />
          <path d="M-41 3-35 0-6 13Q0 16 6 13L35 0 41 3Q44 6 40 8L6 24Q0 27-6 24L-40 8Q-44 6-41 3Z" opacity=".82" />
          <path d="M-38-16-5-33Q0-35 5-33L38-16Q43-13 38-10L5 6Q0 9-5 6L-38-10Q-43-13-38-16Z" />
        </g>
      </g>
    </g>
    <rect x="260" y="50" width="1032" height="880" fill="transparent" />
  </svg>
</template>

<script setup>
defineProps({ running: Boolean })

function followPointer({ pointerType, currentTarget, clientX, clientY }) {
  if (pointerType !== 'mouse') return
  const rect = currentTarget.getBoundingClientRect()
  currentTarget.style.setProperty('--mx', (clientX - rect.left) * 2 / rect.width - 1)
  currentTarget.style.setProperty('--my', (clientY - rect.top) * 2 / rect.height - 1)
}

function resetPointer({ currentTarget }) {
  currentTarget.style.removeProperty('--mx')
  currentTarget.style.removeProperty('--my')
}
</script>
<style scoped>
.server { display: block; width: 100%; height: 100%; overflow: visible; --mx: 0; --my: 0; }
.orbit { transform: translate(792px, 431px) rotate(-20.6deg); }
.specular { opacity: .38; }
.mmui-theme-root[data-mmui-theme='dark'] .atmosphere { opacity: .62; }
.leds, .spark { opacity: 0; }
.live .leds { opacity: 1; }
@media (prefers-reduced-motion: no-preference) {
  .live .stack { animation: hover-rack 6s ease-in-out infinite; }
  .live .tiles { animation: hover-rack 7.5s ease-in-out -3s infinite; }
  .live .spark { animation: orbit-light 6s linear infinite; }
  .live .leds { animation: pulse 2.8s ease-in-out infinite alternate; }
}
@media (hover: hover) and (pointer: fine) and (prefers-reduced-motion: no-preference) {
  .orbit, .upper, .specular { transition: transform .48s ease-out, opacity .35s; }
  .stack, .tiles { transition: translate .35s ease-out; }
  .server:hover .orbit { transform: translate(792px, 431px) rotate(calc(-27deg + 6deg * var(--my))); }
  .server:hover .upper { transform: translateY(-28px); }
  .server:hover .stack { translate: calc(17px * var(--mx)) calc(13px * var(--my)); }
  .server:hover .tiles { translate: calc(-25px * var(--mx)) calc(-21px * var(--my)); }
  .server:hover .specular { opacity: .82; }
  .specular > * { transition: translate .3s ease-out; }
  .server:hover .specular > * { translate: calc(134px * var(--mx)) calc(88px * var(--my)); }
}
@keyframes hover-rack { 50% { transform: translateY(-13px); } }
@keyframes orbit-light {
  0% { stroke-dashoffset: -950; opacity: 0; }
  20%, 80% { opacity: 1; }
  100% { stroke-dashoffset: 70; opacity: 0; }
}
@keyframes pulse { to { opacity: .52; } }
</style>
