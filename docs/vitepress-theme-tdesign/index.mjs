import DefaultTheme from 'vitepress/theme'
import 'tdesign-vue-next/es/style/index.css'
import DocsHome from './DocsHome.vue'
import './theme.css'

export default {
  extends: DefaultTheme,
  enhanceApp({ app }) {
    app.component('DocsHome', DocsHome)
  }
}
