import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { installPortalComponents } from './portal-components'
import 'ant-design-vue/dist/reset.css'
import './mmui/styles/global.css'
import App from './App.vue'
import './styles/mmui-adaptation.css'

createApp(App).use(createPinia()).use(installPortalComponents).mount('#app')
