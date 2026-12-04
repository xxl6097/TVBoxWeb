import { createApp } from 'vue'
import { createPinia } from 'pinia'
// 按需引入实际用到的 Element Plus 组件，而不是整包引入。
// 整包会让首屏无条件加载约 780KB JS + 360KB CSS；这里只保留 11 个组件，
// 样式也只引对应组件（组件的 style/css 会自动带上 popper/overlay 等依赖）。
import {
  ElButton,
  ElDialog,
  ElDropdown,
  ElDropdownItem,
  ElDropdownMenu,
  ElForm,
  ElFormItem,
  ElInput,
  ElOption,
  ElSelect,
  ElSwitch
} from 'element-plus'
import 'element-plus/es/components/button/style/css'
import 'element-plus/es/components/dialog/style/css'
import 'element-plus/es/components/dropdown/style/css'
import 'element-plus/es/components/dropdown-item/style/css'
import 'element-plus/es/components/dropdown-menu/style/css'
import 'element-plus/es/components/form/style/css'
import 'element-plus/es/components/form-item/style/css'
import 'element-plus/es/components/input/style/css'
import 'element-plus/es/components/option/style/css'
import 'element-plus/es/components/select/style/css'
import 'element-plus/es/components/switch/style/css'
import 'element-plus/es/components/message-box/style/css'
import 'element-plus/theme-chalk/dark/css-vars.css'
import App from './App.vue'
import router from './router'
import './styles/main.css'
import { initWS } from './ws'
import { initPWA } from './pwa'
import { setUnauthorizedHandler } from './api'
import { markUnauthorized } from './auth'

const app = createApp(App)

app.config.errorHandler = (err, _instance, info) => {
  console.error('[APP ERROR]', info, err, (err as Error)?.stack)
}

for (const c of [
  ElButton,
  ElDialog,
  ElDropdown,
  ElDropdownItem,
  ElDropdownMenu,
  ElForm,
  ElFormItem,
  ElInput,
  ElOption,
  ElSelect,
  ElSwitch
]) {
  app.component(c.name!, c)
}

// 全局兜底：任意图片加载失败时隐藏，露出父容器的占位底色（避免黑块）
document.addEventListener(
  'error',
  (e) => {
    const el = e.target as HTMLElement
    if (el && el.tagName === 'IMG') {
      el.style.display = 'none'
    }
  },
  true
)

app.use(createPinia())
app.use(router)

// 会话失效（任意 API 返回 401）时统一跳登录页，并带上当前路径方便登录后回跳
setUnauthorizedHandler(() => {
  markUnauthorized()
  const cur = router.currentRoute.value
  if (cur.name === 'login') return
  router.replace({ name: 'login', query: cur.fullPath !== '/' ? { redirect: cur.fullPath } : {} })
})

// 移除 index.html 的首屏骨架；Vue 挂载后由 App.vue 的启动态接力，
// 两者视觉一致，所以用户看不到跳变。
document.getElementById('boot')?.remove()

app.mount('#app')

// 初始化 WebSocket 连接（非阻塞）
initWS().catch(console.error)

// 初始化 PWA（注册 Service Worker + 离线状态检测，非阻塞）
initPWA().catch(console.error)
