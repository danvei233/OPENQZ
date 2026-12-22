<script setup>
import { fromMarkdown } from 'mdast-util-from-markdown'
import { computed, h } from 'vue'

const props = defineProps({ notes: { type: String, required: true } })
const tags = { paragraph: 'p', strong: 'strong', emphasis: 'em', listItem: 'li', blockquote: 'blockquote', break: 'br', thematicBreak: 'hr' }

// Release notes are remote input. Only create known elements, never HTML or embedded media.
function render(node) {
  const children = node.children?.map(render)
  switch (node.type) {
    case 'text': return node.value
    case 'heading': return h(`h${Math.min(6, node.depth + 2)}`, children)
    case 'list': return h(node.ordered ? 'ol' : 'ul', { start: node.start }, children)
    case 'inlineCode': return h('code', node.value)
    case 'code': return h('pre', h('code', node.value))
    case 'image': return node.alt
    case 'link':
      return /^https?:\/\//i.test(node.url)
        ? h('a', { href: node.url, target: '_blank', rel: 'noopener noreferrer' }, children)
        : children
    default: return tags[node.type] ? h(tags[node.type], children) : children
  }
}

const tree = computed(() => fromMarkdown(props.notes))
const Content = () => render(tree.value)
</script>

<template>
  <article class="notes max-h-96 overflow-auto text-sm leading-6 [overflow-wrap:anywhere]">
    <Content />
  </article>
</template>

<style scoped>
.notes :deep(:is(h3, h4, h5, h6)) {
  margin: 0.6rem 0 0.2rem;
  font-weight: 600;
  font-size: 1rem;
}
.notes :deep(:first-child) {
  margin-top: 0;
}
.notes :deep(ul) {
  list-style: disc;
  padding-left: 1.4rem;
}
.notes :deep(ol) {
  list-style: decimal;
  padding-left: 1.4rem;
}
.notes :deep(code) {
  padding: 0.1rem 0.3rem;
  border-radius: 0.25rem;
  background: var(--muted);
}
.notes :deep(pre) {
  padding: 0.6rem;
  overflow: auto;
  background: var(--muted);
}
.notes :deep(blockquote) {
  padding-left: 0.8rem;
  border-left: 3px solid var(--border);
  color: var(--muted-foreground);
}
.notes :deep(a) {
  text-decoration: underline;
  text-underline-offset: 0.2em;
}
</style>
