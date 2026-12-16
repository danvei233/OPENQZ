<script setup lang="ts">
import { ref } from 'vue'
import { Info, X, Monitor, SquareTerminal, Smartphone } from 'lucide-vue-next'
const panel = ref<HTMLDialogElement>()
</script>
<template>
  <button
    class="aboutButton"
    aria-label="关于我们"
    title="关于我们"
    @click="panel?.showModal()"
  >
    <Info :size="21" /><span>Info</span>
  </button>
  <dialog
    ref="panel"
    aria-label="关于 RemoteWebPlus"
    @click.self="panel?.close()"
  >
    <section>
      <header>
        <span>关于我们</span>
        <button aria-label="关闭关于我们" autofocus @click="panel?.close()">
          <X :size="20" />
        </button>
      </header>
      <div class="identity">
        <span class="mark"
          ><Monitor :size="31" /><SquareTerminal :size="19"
        /></span>
        <div>
          <h2>RemoteWebPlus</h2>
          <p>浏览器里的远程桌面与终端</p>
        </div>
      </div>
      <p>
        我们希望你在电脑、平板和手机上都能顺手地管理远程设备。在「设备」
        里点「编辑」，可以为每台设备单独保存连接偏好。
      </p>
      <ul>
        <li>
          <Monitor />
          <div>
            <b>远程桌面与控制台</b>
            <p>
              在空白处快速点两下，第二下按住拖动即可框选。用鼠标时直接按住左键拖动。
            </p>
          </div>
        </li>
        <li>
          <SquareTerminal />
          <div>
            <b>Linux SSH</b>
            <p>双指捏合或按住 Ctrl 滚动鼠标滚轮，调整终端字号。</p>
          </div>
        </li>
        <li>
          <Smartphone />
          <div>
            <b>移动端</b>
            <p>
              上滑收起顶部控制栏，点横线或下滑展开。轻点图标间隙可显示全屏按钮。
            </p>
          </div>
        </li>
      </ul>
      <footer>
        当前会话由 OpenQZ 授权。切换主机请从对应实例打开远程连接。
        设备偏好保存在当前浏览器。
      </footer>
    </section>
  </dialog>
</template>
<style scoped>
.aboutButton {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  font-size: 15px;
  color: #78befd;
  min-height: 40px;
}
dialog {
  margin: auto;
  width: min(420px, 92vw);
  max-height: 88dvh;
  background: #1c2027;
  border: 1px solid #ffffff26;
  color: #fafbfc;
  border-radius: 18px;
  box-shadow: 0 20px 90px #0009;
  padding: 0;
  text-align: left;
}
dialog::backdrop {
  background: #000a;
  backdrop-filter: blur(6px);
}
section {
  padding: 14px 22px 20px;
}
header,
.identity,
li {
  display: flex;
  align-items: center;
  gap: 14px;
}
header {
  justify-content: space-between;
  color: #c7cbd4;
  font-size: 14px;
}
header button {
  width: 36px;
  height: 36px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: #ffffff0d;
}
.identity {
  margin: 14px 0 16px;
}
.mark {
  width: 54px;
  height: 54px;
  flex-shrink: 0;
  border-radius: 14px;
  background: linear-gradient(140deg, #2287eb, #0752ac);
  display: grid;
  place-items: center;
  position: relative;
}
.mark svg + svg {
  position: absolute;
  bottom: 8px;
  right: 6px;
  background: #143665;
  border-radius: 4px;
  color: #68f9c5;
}
h2 {
  font-size: clamp(18px, 5.6vw, 23px);
  font-weight: 650;
  letter-spacing: -0.5px;
}
p,
footer {
  color: #bac3cf;
  font-size: 14px;
  line-height: 1.6;
}
ul {
  margin: 18px 0;
  display: grid;
  gap: 13px;
}
li {
  align-items: flex-start;
  font-size: 14px;
  gap: 12px;
}
li svg {
  width: 19px;
  flex-shrink: 0;
  color: #78befd;
}
li p {
  margin-top: 2px;
}
footer {
  border-top: 1px solid #ffffff20;
  padding-top: 12px;
  font-size: 13px;
}
@media (max-width: 380px) {
  .aboutButton span {
    display: none;
  }
}
</style>
