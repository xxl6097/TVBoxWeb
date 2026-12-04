// 大屏遥控模式回归检查（零框架，node 直接跑）。
// 重点守住：只在电视模式生效、播放/直播页不抢方向键、方向键按几何位置移动、
// Backspace 返回，以及设置页有开关和明显的焦点样式。
const { readFileSync } = require('fs')
const path = require('path')

const ROOT = path.resolve(__dirname, '..')
const read = (p) => readFileSync(path.join(ROOT, p), 'utf8')

let pass = 0
let fail = 0
function check(ok, name) {
  if (ok) {
    pass++
    console.log('  ✓ ' + name)
  } else {
    fail++
    console.log('  ✗ ' + name)
  }
}

const nav = read('src/composables/useSpatialNav.ts')
console.log('[空间导航]')
check(/ArrowUp/.test(nav) && /ArrowDown/.test(nav) && /ArrowLeft/.test(nav) && /ArrowRight/.test(nav), '四个方向键')
check(/currentRoute\.value\.name/.test(nav) && /'play'/.test(nav) && /'live'/.test(nav), '播放页/直播页不抢方向键')
check(/getBoundingClientRect/.test(nav) && /moveFocus/.test(nav), '按几何位置计算下一焦点')
check(/scrollIntoView/.test(nav), '移动焦点后滚入可视区')
check(/BrowserBack|Backspace/.test(nav), '支持遥控器返回键')
check(/yz_tv_mode/.test(nav), '模式开关持久化')
check(/el-overlay/.test(nav), '弹层打开时只在弹层内导航')

console.log('\n[设置与样式]')
const settings = read('src/views/SettingsView.vue')
check(/setTvMode/.test(settings) && /大屏遥控模式/.test(settings), '设置页有开关')
const css = read('src/styles/main.css')
check(/body\.tv-mode :focus/.test(css), '电视模式有明显焦点描边')
const app = read('src/App.vue')
check(/initSpatialNav/.test(app), 'App 启动时初始化')

console.log(`\n${fail === 0 ? '全部通过' : fail + ' 项失败'}（${pass} 通过）`)
process.exit(fail === 0 ? 0 : 1)
