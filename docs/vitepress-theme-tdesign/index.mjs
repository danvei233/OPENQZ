import DefaultTheme from 'vitepress/theme'
import { onContentUpdated } from 'vitepress'
import 'tdesign-vue-next/es/style/index.css'
import DocsHome from './DocsHome.vue'
import './theme.css'

export default {
  extends: DefaultTheme,
  setup() {
    onContentUpdated(() => {
      for (const image of document.querySelectorAll('.vp-doc p > img:only-child')) {
        if (image.closest('a') || !image.src.startsWith(location.origin + '/')) continue
        const link = document.createElement('a')
        link.className = 'td-screenshot'
        link.href = image.src
        link.target = '_blank'
        link.rel = 'noopener'
        link.title = '在新标签页查看原图'
        image.replaceWith(link)
        link.append(image, '查看原图 ↗')
      }
    })
  },
  enhanceApp({ app }) {
    app.component('DocsHome', DocsHome)
  }
}
