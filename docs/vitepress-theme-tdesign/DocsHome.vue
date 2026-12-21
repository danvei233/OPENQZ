<script setup>
import { useData, withBase } from 'vitepress'
import { Button as TButton } from 'tdesign-vue-next/es/button/index.mjs'
import ArrowRightIcon from 'tdesign-icons-vue-next/esm/components/arrow-right.js'
import ServerIcon from 'tdesign-icons-vue-next/esm/components/server.js'
import LayersIcon from 'tdesign-icons-vue-next/esm/components/layers.js'
import DesktopIcon from 'tdesign-icons-vue-next/esm/components/desktop.js'
import SwapIcon from 'tdesign-icons-vue-next/esm/components/swap.js'
import LinkIcon from 'tdesign-icons-vue-next/esm/components/link.js'
import CodeIcon from 'tdesign-icons-vue-next/esm/components/code.js'
import BookIcon from 'tdesign-icons-vue-next/esm/components/book.js'
import Artwork from './Artwork.vue'

const { frontmatter } = useData()
const icons = { server: ServerIcon, layers: LayersIcon, desktop: DesktopIcon, swap: SwapIcon, link: LinkIcon, code: CodeIcon }
function url(path) {
  // 原生链接在静态主机上也可以直接打开、复制和新建标签页。
  if (!path.startsWith('/') || path.startsWith('//')) return path
  const [page] = path.split(/[?#]/)
  return withBase(page.endsWith('/') || page.split('/').pop().includes('.') ? path : page + '.html' + path.slice(page.length))
}
</script>

<template>
  <div class="td-home" v-if="frontmatter.landing">
    <div class="td-intro">
      <div class="td-wrap">
        <div class="td-copy">
          <h1>{{ frontmatter.landing.title }}</h1>
          <p>{{ frontmatter.landing.description }}</p>
          <div class="td-actions">
            <TButton v-for="({ text, link }, i) in frontmatter.landing.actions" :key="link"
              :theme="i ? 'default' : 'primary'" :variant="i ? 'outline' : 'base'" :href="url(link)" size="large">
              {{ text }} <ArrowRightIcon v-if="i === 0" />
            </TButton>
          </div>
        </div>
        <Artwork />
      </div>
    </div>
    <section class="td-catalog td-wrap">
      <h2>{{ frontmatter.landing.heading }}</h2>
      <div class="td-grid">
        <section v-for="group in frontmatter.landing.groups" :key="group.title">
          <h3><component :is="icons[group.icon] || BookIcon" />{{ group.title }}</h3>
          <a v-for="[text, link] in group.links" :key="link" :href="url(link)">{{ text }} <ArrowRightIcon /></a>
        </section>
      </div>
    </section>
  </div>
</template>
