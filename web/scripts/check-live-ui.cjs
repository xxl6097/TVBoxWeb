#!/usr/bin/env node
/**
 * 直播页（鸿蒙版 SwiftTV 式一体化）回归检查 —— 静态分析，不需要浏览器。
 *
 * 为什么要有这个脚本：直播页是「全屏播放 + 抽屉 + HUD + 数字键」的组合，
 * 任何一处被改回旧的「网格页 + el-dialog」都会让体验断层，但这类退化
 * 在单元测试里看不出来。这里把和鸿蒙版对齐的关键结构、行为、视觉令牌
 * 逐条钉住。
 *
 * 覆盖线上真实出现/要求过的点：
 *  1. 进直播页即全屏播放，不放 TopBar（鸿蒙版直播页没有顶栏）
 *  2. 点画面开抽屉；抽屉里左分组树 + 右频道纵向列表
 *  3. 换台 HUD（台号 + 台名 + 正在播出 + 进度线）与数字键 OSD
 *  4. 换源 / 检测 / 刷新 / 节目单 收进抽屉工具栏，不再用 el-dialog
 *  5. Obsidian Crystal 令牌（纯无彩色暗色 + 瓷器白聚焦，零黄）
 *  6. 窄屏改单栏：隐藏分组树、用横向胶囊、抽屉占满宽度
 *  7. 播放核心：探活 → 换备用线路 → 自动跳台；切后台释放播放器
 *  8. 应用图标已换成鸿蒙版（PWA maskable 单独出图、Service Worker 版本号已升）
 *
 * 跑法：node scripts/check-live-ui.cjs
 */
const { readFileSync, existsSync } = require('fs')
const path = require('path')

const ROOT = path.resolve(__dirname, '..')
const read = (p) => readFileSync(path.join(ROOT, p), 'utf8')

function stripComments(code) {
  return code
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .split('\n')
    .map((l) => l.replace(/(^|[^:])\/\/.*$/, '$1'))
    .join('\n')
}

let failed = 0
let passed = 0
function check(ok, label) {
  if (ok) {
    passed++
    console.log('  ✓ ' + label)
  } else {
    failed++
    console.log('  ✗ ' + label)
  }
}

const livePath = 'src/views/LiveView.vue'
const raw = read(livePath)
const src = stripComments(raw)
const css = src.slice(src.indexOf('<style'))
const tpl = src.slice(src.indexOf('<template>'), src.indexOf('<style'))

// ===================== 1. 全屏播放 =====================
console.log('\n[结构] 进入即全屏播放')
check(!/import TopBar/.test(src) && !/<TopBar/.test(tpl), '不放 TopBar（鸿蒙版直播页全屏无顶栏）')
check(/<video\b/.test(tpl), '有内嵌 <video>，不再跳播放页')
check(/playsinline/.test(tpl), 'video 带 playsinline（手机上不弹系统全屏）')
check(/position:\s*fixed;\s*inset:\s*0/.test(css), '.live 固定铺满视口')
check(/class="stage-hit"/.test(tpl), '画面之上有独立的点击层（点画面开抽屉）')
check(/autoPlay\(\)/.test(src), '进页面自动起播第一个可用台')
check(/setPlaylist\(all, 0\)/.test(src), '自动起播用全量频道、从第 1 台开始')

// ===================== 2. 抽屉 =====================
console.log('\n[结构] 左侧抽屉（分组树 + 频道列表）')
check(/class="drawer"/.test(tpl), '有抽屉容器')
check(/<nav class="tree">/.test(tpl), '抽屉里有一级/二级/三级分组树')
check(/class="ch-list"/.test(tpl), '抽屉里有频道纵向列表')
check(/function pick1\(/.test(src) && /function pick2\(/.test(src) && /function pick3\(/.test(src), '三级分组选择齐全')
check(/function toggleDrawer\(/.test(src), '点画面 / OK 键切换抽屉')
check(
  /function scrollToCurrent/.test(src) && /scrollTop/.test(src) && /visibleChannels/.test(src),
  '打开抽屉时把当前频道滚到可视区（窗口化列表按行高计算 scrollTop）'
)
check(/class="ch-fav"/.test(tpl) && /toggleLiveFav/.test(src), '频道行上有收藏星标')
check(/class="ch-logo"/.test(tpl) && /class="ch-ph"/.test(tpl), '频道行有台标 + 首字占位')

// ===================== 3. HUD / 数字键 =====================
console.log('\n[结构] 换台 HUD 与数字键 OSD')
check(/class="hud"/.test(tpl), '换台 HUD 胶囊存在')
check(/hud-num/.test(tpl) && /hud-name/.test(tpl) && /hud-epg/.test(tpl), 'HUD 含台号 / 台名 / 正在播出')
check(/hud-track/.test(tpl), 'HUD 含节目进度细线')
check(/const HUD_MS = 5000/.test(src), 'HUD 5 秒后自动收起')
check(/class="numpad"/.test(tpl), '数字键 OSD 存在（右上角）')
check(/const NUMPAD_MS = 1500/.test(src), '数字键 1.5 秒后自动确认')
check(/function typeDigit\(/.test(src) && /function commitNumpad\(/.test(src), '数字键输入 / 确认换台')

// ===================== 3.5 全屏 =====================
console.log('\n[全屏] 直播页原生全屏（Fullscreen API）')
const fsUtilPath = 'src/utils/fullscreen.ts'
check(existsSync(path.join(ROOT, fsUtilPath)), '存在全屏工具 utils/fullscreen.ts')
const fsUtil = read(fsUtilPath)
check(/export function isFullscreen/.test(fsUtil), 'isFullscreen 兼容各内核前缀')
check(/webkitRequestFullscreen/.test(fsUtil) && /mozRequestFullScreen/.test(fsUtil), 'webkit / moz 前缀兜底')
check(/export async function toggleFullscreen/.test(fsUtil), 'toggleFullscreen 返回明确结果')
check(/export async function exitFullscreen/.test(fsUtil), 'exitFullscreen 可单独调用')
check(/export function onFullscreenChange/.test(fsUtil), 'onFullscreenChange 订阅状态变化')
check(/'fullscreenchange'/.test(fsUtil) && /'webkitfullscreenchange'/.test(fsUtil), '同时监听 webkit 前缀事件')
check(/orientation\?\.lock\?\.\('landscape'\)/.test(fsUtil), '手机全屏时尝试锁横屏')
check(/from '@\/utils\/fullscreen'/.test(src), 'LiveView 引入了全屏工具')
check(/ref="liveEl"/.test(tpl) && /const liveEl = ref<HTMLElement \| null>/.test(src), '全屏请求的是直播页根节点')
check(/async function toggleFs\(/.test(src) && /toggleFullscreen\(liveEl\.value\)/.test(src), '有 toggleFs 切全屏')
check(/class="round-btn"[^>]*@click\.stop="toggleFs"/.test(tpl.replace(/\n/g, ' ')), '右下角有全屏按钮')
check(/aria-label="fsOn \? '退出全屏' : '全屏'"/.test(tpl), '全屏按钮有无障碍标签且随状态变化')
check(/offFsListener = onFullscreenChange\(syncFs\)/.test(src), '挂载时订阅全屏状态（Esc 退出后图标能复位）')
check(/if \(e\.key === 'f' \|\| e\.key === 'F'\)/.test(src), '键盘 f 切换全屏（与播放页一致）')
check(/if \(fsOn\.value \|\| isFullscreen\(\)\) \{[\s\S]{0,80}exitFullscreen/.test(src), 'Esc 优先退全屏，不会同时返回上一页')
check(/当前浏览器不支持页面全屏/.test(src), '不支持全屏时给出人话提示（iOS）')
check(/\.live:fullscreen\s*\{/.test(css), 'CSS 兜底 :fullscreen 铺满视口')
check(/\.corner-tools\s*\{/.test(css) && /\.round-btn\s*\{/.test(css), '右下角工具组（静音 + 全屏）样式存在')

// ===================== 4. 工具栏 =====================
console.log('\n[结构] 工具栏与面板')
check(!/<el-dialog/.test(tpl), '不再用 el-dialog（测速 / 节目单都改成自绘面板）')
check(!/<el-select|<el-input|<el-button/.test(tpl), '直播页不再依赖 Element Plus 控件')
const toolBtn = (label) =>
  new RegExp('<button[^>]*class="tool-btn"[^>]*>[\\s\\S]{0,90}?' + label).test(tpl)
for (const label of ['换源', '刷新']) {
  check(toolBtn(label), `抽屉工具栏有「${label}」按钮`)
}
check(toolBtn("'停止' : '检测'"), '抽屉工具栏有「检测/停止」按钮')
check(toolBtn('节目单'), '抽屉工具栏有「节目单」按钮')
check(/class="panel speed-panel"/.test(tpl), '测速排行面板存在')
check(/class="panel epg-panel"/.test(tpl), '节目单面板存在')
check(/class="epg-url-input"/.test(tpl), '节目单面板里保留了 EPG 地址输入（原来在弹窗里）')

// ===================== 5. 视觉令牌 =====================
console.log('\n[视觉] SwiftTV Obsidian Crystal 令牌')
const tokens = [
  ['--lt-canvas', '#07090d'],
  ['--lt-ink', '#f6f8fc'],
  ['--lt-ink-on-porcelain', '#0a0d13'],
  ['--lt-porcelain', '#f3f6fb'],
  ['--lt-sage', '#3ec482'],
  ['--lt-danger', '#f27474'],
  ['--lt-panel-radius', '24px'],
  ['--lt-card-radius', '18px'],
  ['--lt-row-radius', '13px']
]
for (const [name, val] of tokens) {
  check(new RegExp(name + ':\\s*' + val.replace('#', '#')).test(css), `令牌 ${name} = ${val}`)
}
check(!/#ffeb3b|#ffe|var\(--selected\)|#ffd54f/i.test(css), '直播页零黄色（与其余页面的 FongMi 黄选中刻意不同）')
check(/\.tree-row\.on\s*\{[^}]*background:\s*var\(--lt-porcelain\)/.test(css), '分组选中态 = 瓷器白底')
check(/\.ch\.cur\s*\{[^}]*background:\s*var\(--lt-porcelain\)/.test(css), '当前频道 = 瓷器白底')
check(/--lt-panel-frost:\s*rgba\(/.test(css) && /backdrop-filter:\s*blur/.test(css), '抽屉是磨砂暗水晶（半透明 + blur）')

// ===================== 6. 窄屏 =====================
console.log('\n[自适应] 手机竖屏改单栏')
const narrowIdx = css.indexOf('@media (max-width: 720px)')
check(narrowIdx > 0, '存在 720px 窄屏断点')
const narrow = narrowIdx >= 0 ? css.slice(narrowIdx) : ''
check(
  /\.drawer\s*\{[^}]*width:\s*clamp\(240px,\s*64%,\s*360px\)/.test(narrow),
  '窄屏抽屉只占左侧 64%（留出画面，点右侧即可收起）'
)
check(!/\.drawer\s*\{[^}]*width:\s*100%/.test(narrow), '窄屏抽屉不再整屏铺满')
check(/\.ch-idx,\s*\n?\s*\.ch-lines\s*\{[^}]*display:\s*none/.test(narrow), '窄屏频道行省掉序号/线路数，宽度让给台名')
check(/\.d-current\s*\{[^}]*display:\s*none/.test(narrow), '窄屏顶栏让出「当前台名」，保证返回/关闭不被挤走')
check(
  /\.ch\.cur \.ch-fav\s*\{[^}]*color:\s*rgba\(10, 13, 19/.test(css),
  '当前行是白底，星标必须换成深色（浅色令牌在白底上看不见）'
)
check(/\.tree\s*\{[^}]*display:\s*none/.test(narrow), '窄屏隐藏分组树')
check(/\.chips-wrap\s*\{[^}]*display:\s*block/.test(narrow), '窄屏改用横向分组胶囊')
check(/\.d-body\s*\{[^}]*flex-direction:\s*column/.test(narrow), '窄屏抽屉单栏')

// ===================== 7. 播放核心 =====================
console.log('\n[播放] 探活 / 换线 / 跳台 / 生命周期')
check(/const LIVE_SKIP_MAX = 4/.test(src), '连续跳台上限 4（与鸿蒙版一致）')
check(/const LIVE_PROBE_MAX = 7/.test(src), '一次换台最多探 7 条地址')
check(/async function probeLive\(/.test(src) && /api\.peek\(/.test(src), '起播前先探活')
check(/跳过失效频道 → /.test(src), '主线路和备用线路都失效时自动跳到下一个台')
check(/该线路不可用，已换用备用线路/.test(src), '播放中失败先换同频道备用线路')
check(/maxBufferLength:\s*10/.test(src), '直播用低延迟缓冲配置')
check(/visibilitychange/.test(src) && /document\.hidden/.test(src), '切后台释放播放器（直播不能续播）')
check(/failedUrls/.test(src) && /markCleanFail\(/.test(src), '失败线路沉底 + 干净上游冷却')
check(/normalizeLiveUrl/.test(src), '播放前规范化地址（双斜杠会 403）')
check(/proxied\(/.test(src), '直播流走 /api/proxy（绕开跨域）')

// ===================== 8. 节目单 =====================
console.log('\n[节目单] 批量接口与降级')
check(/api\.liveEpgBatch\(/.test(src), '节目单用批量接口（不再一台一请求）')
check(/for \(let i = 0; i < names\.length; i \+= 300\)/.test(src), '批量节目单按 300 个名字分批')
check(/epgBrief/.test(src) && /epgLine\(/.test(src), '频道行显示「现在播什么」')
check(/epgNextLine\(/.test(src), '节目单面板显示「接下来」')
check(/toggleEpgDetail/.test(src), '节目单可展开单台完整节目列表')
check(/catch[\s\S]{0,120}epgRefreshing\.value = false/.test(src), '节目单失败不影响直播')
check(/api\.setPrefs\(\{ epgUrl/.test(src), '节目单面板能保存 EPG 地址')

// ===================== 9. 图标 =====================
console.log('\n[图标] 已换成鸿蒙版应用图标')
const iconDir = path.join(ROOT, 'public/icons')
const icons = [
  'app_icon.png',
  'icon-192.png',
  'icon-512.png',
  'icon-maskable-192.png',
  'icon-maskable-512.png',
  'apple-touch-icon.png',
  'favicon-32.png'
]
for (const f of icons) {
  check(existsSync(path.join(iconDir, f)), `存在图标 ${f}`)
}
const manifest = JSON.parse(read('public/manifest.json'))
const srcs = manifest.icons.map((i) => i.src)
check(srcs.includes('/icons/icon-maskable-512.png'), 'manifest 的 512 maskable 用单独出的满幅图')
check(manifest.icons.some((i) => i.sizes === '192x192' && i.purpose === 'any'), 'manifest 保留 192 any')
check(manifest.icons.some((i) => i.sizes === '512x512' && i.purpose === 'any'), 'manifest 保留 512 any')

const sw = read('public/sw.js')
check(/(?:yzz-v[3-9]|yzz-v\d{2,})/.test(sw), 'Service Worker 版本号已升（否则老用户一直看到旧图标）')
check(sw.includes("'/icons/icon-maskable-512.png'"), 'maskable 512 已进预缓存')

const indexHtml = read('index.html')
check(/\/icons\/app_icon\.png/.test(indexHtml), '首屏骨架用鸿蒙版图标')
const appVue = read('src/App.vue')
check(/\/icons\/app_icon\.png/.test(appVue), '启动页也用鸿蒙版图标')
check(existsSync(path.join(ROOT, 'scripts/make-icons.py')), '图标生成脚本在（改图标只需换 app_icon.png 再跑一次）')

// ===================== 10. 后端配套 =====================
console.log('\n[后端] 批量节目单 + 失效频道名单')
const epgGo = read('../internal/live/epg.go')
const apiGo = read('../internal/api/api.go')
check(/func FetchEPGBriefCtx\(/.test(epgGo), 'live 包提供 FetchEPGBriefCtx')
check(/func hLiveEpgBatch\(/.test(apiGo), 'api 注册了 hLiveEpgBatch')
check(/\/api\/live\/epg\/batch/.test(apiGo), '路由 /api/live/epg/batch 已注册')
check(/"deadURLs"/.test(apiGo), '频道检测回传 deadURLs（前端要逐行标灰）')
check(/func channelMatch\([\s\S]{0,400}!strings\.HasPrefix/.test(epgGo), '台名匹配守住数字边界（CCTV1 不命中 CCTV13）')

// ===================== 11. 工具模块 =====================
console.log('\n[工具] 直播地址规范化 / 干净上游优先')
const util = read('src/utils/liveStream.ts')
check(/export function normalizeLiveUrl/.test(util), 'normalizeLiveUrl 已移植')
check(/ysp\.cctv\.cn/.test(util), '干净上游特征含央视频官方 CDN')
check(/export function orderLiveUrls/.test(util), 'orderLiveUrls 负责排线路顺序')
check(/markCleanFail/.test(util) && /5 \* 60 \* 1000/.test(util), '干净源失败 5 分钟冷却')

console.log('\n' + (failed === 0 ? '全部通过' : `${failed} 项失败`) + `（${passed} 通过）`)
process.exit(failed === 0 ? 0 : 1)
