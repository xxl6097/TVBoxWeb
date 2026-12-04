<script setup lang="ts">
/**
 * 直播页 —— 对齐鸿蒙版 LivePage.ets 的 SwiftTV 式一体化体验。
 *
 * 和旧版「选台网格 → 跳播放页」不同，这一版：
 *   - 进入即全屏播放第一个可用台，画面无任何遮挡；
 *   - 点画面 / 按 OK 键 → 左侧弹出抽屉（左分组树 + 右频道纵向列表）；
 *   - 换台瞬间底部浮出换台 HUD（台号 + 台标 + 台名 + 正在播出 + 节目进度线），几秒后收起；
 *   - 数字键 0-9 直接输频道号换台（右上角 OSD）；
 *   - 换源 / 检测 / 刷新 / 节目单收进抽屉顶部工具栏。
 *
 * 视觉是 SwiftTV 的 Obsidian Crystal：纯无彩色暗色 + 瓷器白聚焦，零黄零金，
 * 与其余页面的 FongMi 黄选中刻意不同（令牌见下方 :root 里的 --lt-*）。
 * 直播页固定深色：它铺在视频画面上，跟着浅色主题走会看不清。
 *
 * 播放核心从 PlayerView 的直播分支精简内嵌（hls.js + /api/proxy + 探活换线换台）：
 * 直播不解析、不续播、不倍速，探活通过后再起播，坏线路自己换、坏频道自动跳。
 */
import { ref, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, proxied, humanizeApiError, imgUrl } from '@/api'
import { useAppStore } from '@/stores/app'
import type {
  LiveDir,
  Channel,
  RawLive,
  LiveScore,
  EpgBrief,
  EpgResult
} from '@/types'
import { normalizeLiveUrl, hasCleanHint, markCleanFail, orderLiveUrls } from '@/utils/liveStream'
import {
  exitFullscreen,
  isFullscreen,
  onFullscreenChange,
  toggleFullscreen,
  tryLockLandscape,
  tryUnlockOrientation
} from '@/utils/fullscreen'

const router = useRouter()
const app = useAppStore()

/** 开播前探活单条流的超时由后端控制（2.5s），这里只限制跳台次数 */
const LIVE_SKIP_MAX = 4
/** 一次换台最多探几条地址 */
const LIVE_PROBE_MAX = 7
/** 换台 HUD 显示时长 */
const HUD_MS = 5000
/** 数字键输入自动确认时长 */
const NUMPAD_MS = 1500
/** 节目单面板一次最多列多少台 */
const EPG_PANEL_CAP = 300
/** 检测一次最多测多少台（后端上限 40） */
const CHECK_CAP = 40

// ==================== 目录 / 源 ====================

const root = ref<LiveDir | null>(null)
const loading = ref(true)
const bootErr = ref('')
const url = ref('')
const sources = ref<RawLive[]>([])
const selFav = ref(false)
const sel1 = ref(-1)
const sel2 = ref(-1)
const sel3 = ref(-1)
const kw = ref('')

// ==================== 收藏 ====================

const favs = ref<Channel[]>([])
const favKeys = computed(() => new Set(favs.value.map((c) => c.name + '|' + c.url)))

// ==================== 播放 ====================

const videoEl = ref<HTMLVideoElement | null>(null)
/** 直播页根节点：全屏 API 请求的是它（铺满整屏的 .live） */
const liveEl = ref<HTMLElement | null>(null)
const fsOn = ref(false)
let offFsListener: (() => void) | null = null
const playlist = ref<Channel[]>([])
const idx = ref(0)
const playing = ref(false)
const buffering = ref(false)
const resolving = ref(false)
const errMsg = ref('')
const curName = ref('')
const curNum = ref('')
const curLogo = ref('')
const muted = ref(false)
/** 浏览器拦截了自动播放，需要用户点一下 */
const blocked = ref(false)

let hls: any = null
let HlsLib: any = null
let hlsRecover = 0
let closed = false
let playToken = 0
/**
 * 播放器代次：每次 destroyPlayer / initPlayer 都 +1。
 * initPlayer 里有 await（动态 import hls.js），等待期间用户可能已经换台；
 * 回来发现代次对不上就直接放弃，避免两个 hls 实例同时拉流。
 */
let playerGen = 0
let liveFail = 0
/** 当前频道实际在试的线路列表，以及试到第几条（播放中失败时往后换） */
let curLines: string[] = []
let curLineIdx = 0
/** 本机会话内播不出来的地址：排线路时沉到后面，别每次都先撞它 */
const failedUrls = new Set<string>()

// ==================== 抽屉 / HUD / 数字键 ====================

const drawer = ref(false)
const drawerEl = ref<HTMLElement | null>(null)
const hudOn = ref(false)
const hudNum = ref('')
const hudName = ref('')
const hudEpg = ref('')
const hudLogo = ref('')
const hudStart = ref(0)
const hudStop = ref(0)
const numpad = ref('')
const numpadName = ref('')
const hint = ref('')

let hudTimer = 0
let numTimer = 0
let hintTimer = 0

// ==================== 测速 / 检测 ====================

const speedOpen = ref(false)
const scores = ref<LiveScore[]>([])
const testing = ref(false)
const testProgress = ref('')
const checking = ref(false)
const checkGen = ref(0)
const deadSet = ref<Set<string>>(new Set())

// ==================== EPG ====================

const epgOn = ref(false)
const epgUrl = ref('')
const epgBrief = ref<Map<string, EpgBrief>>(new Map())
const epgOpen = ref(false)
const epgKw = ref('')
const epgRefreshing = ref(false)
const epgAt = ref('')
const epgDetailName = ref('')
const epgDetail = ref<EpgResult | null>(null)
const epgDetailLoading = ref(false)
const epgEditUrl = ref(false)

// ==================== 目录取数 ====================

function collectDir(n: LiveDir, out: Channel[]): void {
  out.push(...n.channels)
  for (const c of n.children) collectDir(c, out)
}

const allChannels = computed<Channel[]>(() => {
  const out: Channel[] = []
  if (root.value) collectDir(root.value, out)
  return out
})

const l1 = computed<LiveDir[]>(() => root.value?.children ?? [])

const l2 = computed<LiveDir[]>(() => {
  if (sel1.value < 0 || sel1.value >= l1.value.length) {
    const out: LiveDir[] = []
    for (const d of l1.value) out.push(...d.children)
    return out
  }
  return l1.value[sel1.value]?.children ?? []
})

const l3 = computed<LiveDir[]>(() => {
  if (sel2.value < 0 || sel2.value >= l2.value.length) {
    const out: LiveDir[] = []
    for (const d of l2.value) out.push(...d.children)
    return out
  }
  return l2.value[sel2.value]?.children ?? []
})

/**
 * 当前选中分组下的频道（与鸿蒙版 rawChannels 同序：优先最深一级的选择）。
 * 选择在三级目录里可能是「一级选中、二级未选」，这时取整个一级子树。
 */
const rawChannels = computed<Channel[]>(() => {
  const a = l3.value
  if (sel3.value >= 0 && sel3.value < a.length) {
    const out: Channel[] = []
    collectDir(a[sel3.value], out)
    return out
  }
  const b = l2.value
  if (sel2.value >= 0 && sel2.value < b.length) {
    const out: Channel[] = []
    collectDir(b[sel2.value], out)
    return out
  }
  const c = l1.value
  if (sel1.value >= 0 && sel1.value < c.length) {
    const out: Channel[] = []
    collectDir(c[sel1.value], out)
    return out
  }
  return allChannels.value
})

const channels = computed<Channel[]>(() => {
  const k = kw.value.trim().toLowerCase()
  // 输入关键词时检索全部频道，而不是只过滤当前分组：
  // 用户在大源里找一个台，不应该先知道它在哪个分组。
  const base = k ? allChannels.value : (selFav.value ? favs.value : rawChannels.value)
  if (!k) return base
  return base.filter((c) => c.name.toLowerCase().includes(k))
})

const chCount = computed(() => channels.value.length)

// ===== 频道列表窗口化 =====
// 频道行是固定高度（桌面 48 / 手机 46），所以只渲染可视区上下几屏的行；
// 上千个频道时 DOM 节点数保持恒定，抽屉滚动不会越来越卡。
const chListEl = ref<HTMLElement | null>(null)
const chScrollTop = ref(0)
const chViewH = ref(800)
const chRowH = ref(48)
const CH_OVERSCAN = 8

function measureChList() {
  const el = chListEl.value
  if (!el) return
  chViewH.value = el.clientHeight || 800
  chRowH.value = window.innerWidth <= 640 ? 46 : 48
  chScrollTop.value = el.scrollTop
}

function onChScroll() {
  const el = chListEl.value
  if (!el) return
  chScrollTop.value = el.scrollTop
  chViewH.value = el.clientHeight || chViewH.value
  chRowH.value = window.innerWidth <= 640 ? 46 : 48
}

const chStart = computed(() =>
  Math.max(0, Math.floor(chScrollTop.value / chRowH.value) - CH_OVERSCAN)
)
const chEnd = computed(() =>
  Math.min(
    chCount.value,
    chStart.value + Math.ceil(chViewH.value / chRowH.value) + CH_OVERSCAN * 2
  )
)
const visibleChannels = computed(() => {
  const start = chStart.value
  return channels.value.slice(start, chEnd.value).map((ch, i) => ({ ch, index: start + i }))
})

// 频道数量变化（刷新源/收藏增减）时把过大的 scrollTop 收回到内容底部，
// 否则窗口会算到列表末尾之外，渲染不出任何行。
watch(chCount, (n) => {
  const max = Math.max(0, n * chRowH.value - chViewH.value)
  if (chScrollTop.value > max) {
    chScrollTop.value = max
    nextTick(() => {
      if (chListEl.value) chListEl.value.scrollTop = max
    })
  }
})

// 切分组 / 搜索后回到顶部并重新测量。
// 不监听 channels 本身：收藏/取消收藏也会让 channels 变化，
// 那样在收藏视图里点一下星标就会把列表弹回顶部。
watch(
  () => `${selFav.value}|${sel1.value}|${sel2.value}|${sel3.value}|${kw.value.trim()}`,
  () => {
    chScrollTop.value = 0
    nextTick(() => {
      if (chListEl.value) chListEl.value.scrollTop = 0
      if (drawer.value) measureChList()
    })
  }
)

function crumb(): string {
  if (selFav.value) return '我的收藏'
  const parts: string[] = []
  if (sel1.value >= 0 && sel1.value < l1.value.length) parts.push(l1.value[sel1.value].name)
  if (sel2.value >= 0 && sel2.value < l2.value.length) parts.push(l2.value[sel2.value].name)
  if (sel3.value >= 0 && sel3.value < l3.value.length) parts.push(l3.value[sel3.value].name)
  let s = parts.length ? parts.join(' › ') : '全部频道'
  if (kw.value.trim()) s += ` · 搜到 ${chCount.value} 台`
  return s
}

function pickFav(): void {
  selFav.value = !selFav.value
  if (selFav.value) {
    sel1.value = -1
    sel2.value = -1
    sel3.value = -1
  } else {
    sel1.value = l1.value.length > 0 ? 0 : -1
    sel2.value = -1
    sel3.value = -1
  }
}

function pick1(i: number): void {
  selFav.value = false
  sel1.value = i
  sel2.value = -1
  sel3.value = -1
}

function pick2(i: number): void {
  selFav.value = false
  sel2.value = i
  sel3.value = -1
}

function pick3(i: number): void {
  selFav.value = false
  sel3.value = i
}

function isSel1(i: number): boolean {
  return !selFav.value && sel1.value === i && sel2.value < 0
}
function isSel2(i: number): boolean {
  return !selFav.value && sel2.value === i && sel3.value < 0
}
function isSel3(i: number): boolean {
  return !selFav.value && sel3.value === i
}

// ==================== 收藏 ====================

function isFav(ch: Channel): boolean {
  return favKeys.value.has(ch.name + '|' + ch.url)
}

async function toggleFav(ch: Channel): Promise<void> {
  try {
    const r = await api.toggleLiveFav(ch)
    favs.value = await api.liveFavs()
    app.showTip(r.added ? `已收藏「${ch.name}」` : `已取消收藏「${ch.name}」`)
  } catch (e) {
    app.showTip('收藏失败：' + humanizeApiError(e))
  }
}

async function loadFavs(): Promise<void> {
  favs.value = await api.liveFavs().catch(() => [])
}

// ==================== 播放核心 ====================

function setPlaylist(list: Channel[], index: number): void {
  playlist.value = list.slice()
  idx.value = Math.max(0, Math.min(index, Math.max(0, list.length - 1)))
}

function currentChannel(): Channel | null {
  return playlist.value[idx.value] ?? null
}

function hasNext(): boolean {
  return idx.value + 1 < playlist.value.length
}

/** 全量频道里按台名建线路索引（跨分组同名台合并，与鸿蒙版 buildNameIndex 一致） */
function nameIndex(): Map<string, string[]> {
  const m = new Map<string, string[]>()
  for (const c of allChannels.value) {
    let arr = m.get(c.name)
    if (!arr) {
      arr = []
      m.set(c.name, arr)
    }
    for (const u of c.urls?.length ? c.urls : [c.url]) {
      if (u && !arr.includes(u)) arr.push(u)
    }
    if (c.url && !arr.includes(c.url)) arr.push(c.url)
  }
  return m
}

function linesFor(ch: Channel, index: Map<string, string[]>): string[] {
  const raw = [...(ch.urls?.length ? ch.urls : [ch.url])]
  const same = index.get(ch.name)
  if (same) {
    for (const u of same) if (!raw.includes(u)) raw.push(u)
  }
  return orderLiveUrls(raw, failedUrls)
}

function logoOf(name: string): string {
  for (const c of allChannels.value) {
    if (c.name === name && c.logo) return c.logo
  }
  return ''
}

function syncCurrent(ch: Channel): void {
  curName.value = ch.name
  curNum.value = `${idx.value + 1}/${playlist.value.length}`
  curLogo.value = ch.logo || logoOf(ch.name)
}

async function probeLive(u: string): Promise<boolean> {
  if (!u) return false
  try {
    const r = await api.peek(normalizeLiveUrl(u))
    return !!r.alive
  } catch {
    return false
  }
}

async function loadHls(): Promise<any> {
  if (HlsLib) return HlsLib
  const mod = await import('hls.js')
  HlsLib = mod.default || mod
  return HlsLib
}

/** 释放当前播放器。切台/换源/离开页面都走这里。 */
function destroyPlayer(): void {
  playerGen++
  if (hls) {
    try {
      hls.destroy()
    } catch {
      /* ignore */
    }
    hls = null
  }
  const v = videoEl.value
  if (v) {
    try {
      v.pause()
    } catch {
      /* ignore */
    }
  }
  playing.value = false
  buffering.value = false
}

function onAutoplayBlocked(e: any): void {
  // 快速换台时上一次 play() 会被新的 load 打断（AbortError），这不是被浏览器拦截，
  // 不能因此弹「点击播放」。
  if (e?.name === 'AbortError') return
  if (e?.name !== 'NotAllowedError') {
    blocked.value = true
    return
  }
  // 浏览器不允许自动有声播放：先静音起播，喇叭按钮留给用户自己开声音
  const v = videoEl.value
  if (!v) {
    blocked.value = true
    return
  }
  if (!v.muted) {
    v.muted = true
    muted.value = true
    v.play()
      .then(() => {
        blocked.value = false
        app.showTip('浏览器已静音自动播放，点右下角喇叭开启声音')
      })
      .catch(() => {
        blocked.value = true
      })
  } else {
    blocked.value = true
  }
}

async function initPlayer(src: string): Promise<void> {
  const v = videoEl.value
  if (!v || closed || !src) return
  const gen = ++playerGen
  const final = proxied(normalizeLiveUrl(src))
  errMsg.value = ''
  hlsRecover = 0

  // .m3u8 走 hls.js；其余（mp4/ts/flv）交给 <video> 自己判断，
  // 浏览器解不了就会触发 error，由 onPlayFail 换下一条线路。
  if (src.toLowerCase().includes('.m3u8')) {
    const HlsCls = await loadHls()
    // 等 chunk 期间换台了：这一次初始化作废，别把旧台的流挂上去
    if (gen !== playerGen || closed) return
    if (HlsCls?.isSupported()) {
      try {
        v.pause()
        v.removeAttribute('src')
      } catch {
        /* ignore */
      }
      const h = new HlsCls({
        // 直播低延迟：缓冲收紧，否则 1080p 会吃 100MB+ 内存
        maxBufferLength: 10,
        maxMaxBufferLength: 30,
        liveSyncDurationCount: 3
      })
      hls = h
      h.loadSource(final)
      h.attachMedia(v)
      h.on(HlsCls.Events.MANIFEST_PARSED, () => {
        v.play().catch(onAutoplayBlocked)
      })
      h.on(HlsCls.Events.ERROR, (_e: any, data: any) => {
        if (!data?.fatal) return
        if (hlsRecover < 3) {
          hlsRecover++
          if (data.type === HlsCls.ErrorTypes.NETWORK_ERROR) {
            app.showTip('网络抖动，正在恢复…')
            h.startLoad()
            return
          }
          if (data.type === HlsCls.ErrorTypes.MEDIA_ERROR) {
            app.showTip('解码异常，正在恢复…')
            h.recoverMediaError()
            return
          }
        }
        onPlayFail()
      })
      return
    }
  }
  v.src = final
  v.play().catch(onAutoplayBlocked)
}

/**
 * 探活 → 起播。自动起播 / 换台 / 换线 / 重试都走这里。
 * 顺序：主线路 → 同频道备用线路 → 下一个台（最多连跳 LIVE_SKIP_MAX 台）。
 */
async function resolveAndPlay(): Promise<void> {
  const token = ++playToken
  destroyPlayer()
  errMsg.value = ''
  blocked.value = false
  const ch0 = currentChannel()
  if (!ch0) return
  resolving.value = true
  const index = nameIndex()
  let skip = 0
  let tries = 0
  let chosen = ''
  let chosenLines: string[] = []

  while (skip <= LIVE_SKIP_MAX && tries < LIVE_PROBE_MAX) {
    const cur = currentChannel()
    if (!cur) break
    const lines = linesFor(cur, index)
    if (lines.length === 0) break
    let alts = lines.slice(1)
    tries++
    if (await probeLive(lines[0])) {
      chosen = lines[0]
      chosenLines = lines
      break
    }
    while (alts.length > 0 && tries < LIVE_PROBE_MAX) {
      const alt = alts.shift() as string
      tries++
      if (await probeLive(alt)) {
        chosen = alt
        chosenLines = [alt, ...lines.filter((u) => u !== alt)]
        app.showTip('已切到该频道的备用线路')
        break
      }
    }
    if (chosen) break
    if (skip >= LIVE_SKIP_MAX || !hasNext()) break
    idx.value++
    skip++
    liveFail = skip
    const next = currentChannel()
    if (!next) break
    syncCurrent(next)
    app.showTip('跳过失效频道 → ' + next.name)
  }

  if (token !== playToken || closed) {
    resolving.value = false
    return
  }
  if (!chosen) {
    resolving.value = false
    errMsg.value = '这一组频道都打不开。可以换一个分组，或「换源」换一个直播源。'
    return
  }
  curLines = chosenLines
  curLineIdx = 0
  resolving.value = false
  await initPlayer(chosen)
}

function onPlaying(): void {
  playing.value = true
  buffering.value = false
  blocked.value = false
  errMsg.value = ''
  showHud()
}

function onWaiting(): void {
  if (!errMsg.value) buffering.value = true
}

/** 播放失败：先换同频道的备用线路，再自动换下一个台，都不行就报错 */
function onPlayFail(): void {
  if (closed || resolving.value) return
  const failed = curLines[curLineIdx]
  if (failed) {
    failedUrls.add(failed)
    if (hasCleanHint(failed)) markCleanFail()
  }
  if (curLineIdx + 1 < curLines.length) {
    curLineIdx++
    app.showTip('该线路不可用，已换用备用线路')
    destroyPlayer()
    initPlayer(curLines[curLineIdx])
    return
  }
  if (liveFail < 3 && hasNext()) {
    liveFail++
    idx.value++
    const ch = currentChannel()
    if (ch) {
      syncCurrent(ch)
      app.showTip('该频道无法播放，自动换下一个')
      resolveAndPlay()
      return
    }
  }
  errMsg.value = '这条直播流播不了。可以在频道列表里换一台，或「换源」换个直播源。'
  destroyPlayer()
}

function playCurrent(): void {
  const ch = currentChannel()
  if (!ch) return
  syncCurrent(ch)
  liveFail = 0
  resolveAndPlay()
}

async function switchChannel(delta: number): Promise<void> {
  if (closed || playlist.value.length === 0) return
  const next = idx.value + delta
  if (next < 0 || next >= playlist.value.length) {
    app.showTip(delta > 0 ? '已经是最后一个频道' : '已经是第一个频道')
    return
  }
  idx.value = next
  const ch = currentChannel()
  if (!ch) return
  syncCurrent(ch)
  liveFail = 0
  await resolveAndPlay()
}

function tapChannel(ch: Channel): void {
  const list = channels.value
  let at = list.findIndex((c) => c.name === ch.name && c.url === ch.url)
  if (at < 0) at = 0
  setPlaylist(list, at)
  drawer.value = false
  liveFail = 0
  playCurrent()
}

function retry(): void {
  errMsg.value = ''
  liveFail = 0
  playCurrent()
}

function resumePlay(): void {
  const v = videoEl.value
  if (!v) return
  v.muted = muted.value
  v.play()
    .then(() => {
      blocked.value = false
    })
    .catch(() => app.showTip('播放被浏览器拦住了，检查站点的自动播放权限'))
}

function toggleMute(): void {
  const v = videoEl.value
  if (!v) return
  v.muted = !v.muted
  muted.value = v.muted
  app.showTip(v.muted ? '已静音' : '声音已开启')
}

function syncFs(): void {
  fsOn.value = isFullscreen()
}

/**
 * 全屏开关：让浏览器自己的地址栏 / 标签栏也收起来，只留画面。
 * 页面本身已经 fixed 铺满视口，这一步是「真全屏」和「铺满内容区」的区别。
 */
async function toggleFs(): Promise<void> {
  const res = await toggleFullscreen(liveEl.value)
  if (res === 'on') {
    fsOn.value = true
    tryLockLandscape()
    app.showTip('已进入全屏，按 Esc 或再点一次退出')
  } else if (res === 'off') {
    fsOn.value = false
    tryUnlockOrientation()
  } else if (res === 'unsupported') {
    app.showTip('当前浏览器不支持页面全屏；iOS 可「添加到主屏幕」后全屏打开')
  } else {
    app.showTip('进入全屏失败，请检查浏览器的全屏权限')
  }
}

// ==================== HUD ====================

function pad2(n: number): string {
  return n < 10 ? '0' + n : '' + n
}

function hhmm(ms: number): string {
  if (!ms) return '--:--'
  const d = new Date(ms)
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

const hudPct = computed(() => {
  if (!hudStart.value || !hudStop.value || hudStop.value <= hudStart.value) return 0
  const p = (Date.now() - hudStart.value) / (hudStop.value - hudStart.value)
  return Math.min(100, Math.max(0, Math.round(p * 100)))
})

function showHud(): void {
  hudNum.value = curNum.value
  hudName.value = curName.value
  hudLogo.value = curLogo.value
  const b = epgBrief.value.get(curName.value)
  if (b?.now) {
    hudEpg.value = `${b.now.title}  ${hhmm(b.now.start)}-${hhmm(b.now.stop)}`
    hudStart.value = b.now.start
    hudStop.value = b.now.stop
  } else {
    hudEpg.value = ''
    hudStart.value = 0
    hudStop.value = 0
  }
  hudOn.value = true
  if (hudTimer) clearTimeout(hudTimer)
  hudTimer = window.setTimeout(() => {
    hudOn.value = false
    hudTimer = 0
  }, HUD_MS)
}

// ==================== 抽屉 ====================

function toggleDrawer(): void {
  drawer.value = !drawer.value
  if (drawer.value) {
    nextTick(async () => {
      measureChList()
      await scrollToCurrent()
    })
  }
}

async function scrollToCurrent(): Promise<void> {
  await nextTick()
  const el = chListEl.value
  if (!el) return
  measureChList()
  // 当前台可能不在当前分组里；找不到就保持顶部
  const idx = channels.value.findIndex((c) => c.name === curName.value)
  if (idx < 0) return
  el.scrollTop = Math.max(0, idx * chRowH.value - el.clientHeight / 2 + chRowH.value / 2)
  chScrollTop.value = el.scrollTop
}

function goBack(): void {
  // 同播放页：用 state.back 判断有没有上一页，避免直接打开直播页时
  // history.length 把外部历史算进来、back() 反而退出应用
  const back = (window.history.state as { back?: string } | null)?.back
  if (typeof back === 'string' && back.length > 0) router.back()
  else router.replace('/')
}

// ==================== 数字键换台 ====================

function previewNumpad(): void {
  const n = parseInt(numpad.value, 10)
  const all = allChannels.value
  numpadName.value = !isNaN(n) && n >= 1 && n <= all.length ? all[n - 1].name : ''
}

function clearNumpad(): void {
  if (numTimer) {
    clearTimeout(numTimer)
    numTimer = 0
  }
  numpad.value = ''
  numpadName.value = ''
}

function typeDigit(d: string): void {
  numpad.value = numpad.value.length >= 3 ? d : numpad.value + d
  previewNumpad()
  if (numTimer) clearTimeout(numTimer)
  numTimer = window.setTimeout(commitNumpad, NUMPAD_MS)
}

function commitNumpad(): void {
  const n = parseInt(numpad.value, 10)
  const all = allChannels.value
  if (!isNaN(n) && n >= 1 && n <= all.length) {
    const ch = all[n - 1]
    setPlaylist(all, n - 1)
    syncCurrent(ch)
    liveFail = 0
    resolveAndPlay()
  }
  clearNumpad()
}

// ==================== 键盘 ====================

function onKey(e: KeyboardEvent): void {
  const t = e.target as HTMLElement | null
  const typing =
    !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable)
  if (typing) {
    if (e.key === 'Escape') t?.blur()
    return
  }
  if (e.metaKey || e.ctrlKey || e.altKey) return

  // f：全屏 / 退出全屏（与播放页一致）。放在面板判断之前，面板开着也能切。
  if (e.key === 'f' || e.key === 'F') {
    e.preventDefault()
    void toggleFs()
    return
  }

  // 测速 / 节目单面板打开时，键盘只负责关面板：别让数字键在面板背后偷偷换台
  if (speedOpen.value || epgOpen.value) {
    if (e.key === 'Escape') closePanels()
    return
  }

  // 焦点在抽屉里的按钮上时，Enter/Space 交给按钮自己处理：
  // 否则「方向键选台 + Enter」会先触发按钮、又被全局快捷键把抽屉重新打开。
  if (t && t.closest('.drawer') && (e.key === 'Enter' || e.key === ' ')) return

  if (/^[0-9]$/.test(e.key)) {
    e.preventDefault()
    typeDigit(e.key)
    return
  }
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault()
    toggleDrawer()
    return
  }
  if (drawer.value) {
    if (e.key === 'Escape') drawer.value = false
    return
  }
  if (e.key === 'ArrowLeft' || e.key === 'ArrowUp' || e.key === 'PageUp') {
    e.preventDefault()
    switchChannel(-1)
    return
  }
  if (e.key === 'ArrowRight' || e.key === 'ArrowDown' || e.key === 'PageDown') {
    e.preventDefault()
    switchChannel(1)
    return
  }
  if (e.key === 'Backspace') {
    numpad.value = numpad.value.slice(0, -1)
    previewNumpad()
    return
  }
  if (e.key === 'Escape') {
    // 全屏时 Esc 通常被浏览器自己吃掉（直接退全屏），这里兜底一次：
    // 别让「退出全屏」和「返回上一页」同时发生。
    if (fsOn.value || isFullscreen()) {
      void exitFullscreen()
      return
    }
    goBack()
  }
}

// ==================== 测速 / 换源 ====================

interface SourceTarget {
  name: string
  url: string
}

async function targets(): Promise<SourceTarget[]> {
  const out: SourceTarget[] = sources.value.map((s) => ({ name: s.name, url: s.url }))
  const cur = url.value.trim()
  if (cur && !out.some((s) => s.url === cur)) out.push({ name: '当前自定义源', url: cur })
  return out
}

function scoreSeed(t: SourceTarget, state: string): LiveScore {
  return {
    name: t.name,
    url: t.url,
    ok: false,
    ms: -1,
    count: 0,
    alive: 0,
    sampled: 0,
    score: 0,
    state
  }
}

async function openSpeed(): Promise<void> {
  speedOpen.value = true
  if (scores.value.length === 0 && !testing.value) {
    const list = await targets()
    scores.value = list.map((t) => scoreSeed(t, '待测'))
  }
}

async function runSpeed(): Promise<void> {
  if (testing.value) {
    app.showTip('正在测速，请稍等')
    return
  }
  const list = await targets()
  if (list.length === 0) {
    app.showTip('还没有直播源，先去「设置 → 订阅」导入')
    return
  }
  scores.value = list.map((t) => scoreSeed(t, '排队中'))
  testing.value = true
  testProgress.value = `0 / ${list.length}`
  try {
    const results = await api.liveRank(scores.value.map((s) => ({ ...s, state: '' })))
    scores.value = results
    const okList = results.filter((r) => r.ok)
    if (okList.length === 0) {
      app.showTip('所有源都没测通，检查网络后重试')
    } else {
      app.showTip(`测完 ${results.length} 个源，${okList.length} 个可用；建议用「${okList[0].name}」`)
    }
  } catch (e) {
    app.showTip('测速失败：' + humanizeApiError(e))
  } finally {
    testing.value = false
    testProgress.value = ''
  }
}

async function useSource(sc: LiveScore): Promise<void> {
  if (testing.value) {
    app.showTip('正在测速，稍等一下再切换')
    return
  }
  if (sc.url === url.value) {
    speedOpen.value = false
    app.showTip('已经在用这个源')
    return
  }
  url.value = sc.url
  await api.setLiveUrl(sc.url).catch(() => {})
  speedOpen.value = false
  drawer.value = false
  deadSet.value = new Set()
  epgBrief.value = new Map()
  epgOn.value = false
  playlist.value = []
  idx.value = 0
  curName.value = ''
  curNum.value = ''
  curLogo.value = ''
  destroyPlayer()
  app.showTip(`已切到「${sc.name}」，正在重新加载`)
  await boot()
  if (root.value) autoPlay()
  loadEpg(false)
}

// ==================== 检测 ====================

function isDead(ch: Channel): boolean {
  return deadSet.value.has(ch.url)
}

async function checkChannels(): Promise<void> {
  if (checking.value) {
    checkGen.value++
    checking.value = false
    app.showTip('已停止检测')
    return
  }
  const list = channels.value.slice(0, CHECK_CAP)
  if (list.length === 0) {
    app.showTip('当前分组没有频道')
    return
  }
  const gen = ++checkGen.value
  checking.value = true
  app.showTip(`正在检测 ${list.length} 台…`)
  try {
    const r = await api.liveProbeChannels(list)
    if (gen !== checkGen.value) return
    const next = new Set(deadSet.value)
    for (const u of r.deadURLs || []) next.add(u)
    deadSet.value = next
    if (r.dead === 0) {
      app.showTip(`这 ${r.total} 台全部可连`)
    } else {
      app.showTip(
        `${r.total} 台里 ${r.dead} 台连不上，已标灰` +
          (channels.value.length > CHECK_CAP ? `（只测了前 ${CHECK_CAP} 台）` : '')
      )
    }
  } catch (e) {
    if (gen === checkGen.value) app.showTip('检测失败：' + humanizeApiError(e))
  } finally {
    if (gen === checkGen.value) checking.value = false
  }
}

// ==================== EPG ====================

function epgLine(name: string): string {
  const b = epgBrief.value.get(name)
  if (!b?.now) return ''
  return `${b.now.title} ${hhmm(b.now.start)}-${hhmm(b.now.stop)}`
}

function epgNextLine(name: string): string {
  const b = epgBrief.value.get(name)
  if (!b?.next) return ''
  return `接下来：${b.next.title} ${hhmm(b.next.start)}`
}

/**
 * 拉整份频道的节目单。后端一次最多 1000 个名字，这里按 300 一批；
 * 失败不影响直播（没有节目单就只显示台名，和鸿蒙版的降级一致）。
 */
async function loadEpg(force: boolean): Promise<void> {
  const names = allChannels.value.map((c) => c.name)
  if (!names.length || !epgUrl.value) return
  epgRefreshing.value = true
  try {
    const out = new Map<string, EpgBrief>()
    for (let i = 0; i < names.length; i += 300) {
      const chunk = names.slice(i, i + 300)
      const res = await api.liveEpgBatch(chunk, { url: epgUrl.value, force: force && i === 0 })
      for (const b of res) out.set(b.name, b)
    }
    epgBrief.value = out
    epgOn.value = [...out.values()].some((b) => b.has)
    const d = new Date()
    epgAt.value = `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
    if (hudOn.value) showHud()
  } catch (e) {
    if (force) app.showTip('节目单拉取失败：' + humanizeApiError(e))
  } finally {
    epgRefreshing.value = false
  }
}

async function loadPrefsAndEpg(): Promise<void> {
  const p = await api.prefs().catch(() => null)
  if (p && typeof p.epgUrl === 'string') epgUrl.value = p.epgUrl
  if (!epgUrl.value) return
  await loadEpg(false)
}

function openEpg(): void {
  if (channels.value.length === 0) {
    app.showTip('当前分组没有频道')
    return
  }
  if (!epgUrl.value) {
    epgOpen.value = true
    epgEditUrl.value = true
    app.showTip('还没配 EPG 地址，填一个 XMLTV 地址试试')
    return
  }
  epgOpen.value = true
  epgKw.value = ''
  epgDetailName.value = ''
  epgDetail.value = null
  if (!epgOn.value && !epgRefreshing.value) loadEpg(false)
}

const epgRows = computed(() => {
  const cap = channels.value.slice(0, EPG_PANEL_CAP)
  const k = epgKw.value.trim().toLowerCase()
  const rows = cap.map((ch) => ({
    ch,
    brief: epgBrief.value.get(ch.name) || null
  }))
  if (!k) return rows
  return rows.filter(
    (r) =>
      r.ch.name.toLowerCase().includes(k) ||
      (r.brief?.now?.title || '').toLowerCase().includes(k) ||
      (r.brief?.next?.title || '').toLowerCase().includes(k)
  )
})

const epgMatched = computed(() => {
  let n = 0
  for (const ch of channels.value.slice(0, EPG_PANEL_CAP)) {
    if (epgBrief.value.get(ch.name)?.now) n++
  }
  return n
})

const epgTotal = computed(() => Math.min(channels.value.length, EPG_PANEL_CAP))

async function toggleEpgDetail(ch: Channel): Promise<void> {
  if (epgDetailName.value === ch.name) {
    epgDetailName.value = ''
    epgDetail.value = null
    return
  }
  epgDetailName.value = ch.name
  epgDetail.value = null
  if (!epgUrl.value) return
  epgDetailLoading.value = true
  try {
    epgDetail.value = await api.liveEpg(ch.name, epgUrl.value)
  } catch {
    epgDetail.value = null
  } finally {
    epgDetailLoading.value = false
  }
}

async function saveEpgUrl(): Promise<void> {
  const v = epgUrl.value.trim()
  epgUrl.value = v
  await api.setPrefs({ epgUrl: v }).catch(() => {})
  if (!v) {
    epgBrief.value = new Map()
    epgOn.value = false
    app.showTip('已清空 EPG 地址')
    return
  }
  app.showTip('EPG 地址已保存，正在拉取…')
  await loadEpg(true)
}

function closePanels(): void {
  speedOpen.value = false
  epgOpen.value = false
  epgDetailName.value = ''
  epgDetail.value = null
}

function jumpFromEpg(ch: Channel): void {
  epgOpen.value = false
  tapChannel(ch)
}

// ==================== 启动 / 加载 ====================

/** 抓直播频道树。fresh=true 绕过前端 IndexedDB 缓存（工具栏「刷新」用） */
async function fetchChannels(fresh: boolean): Promise<void> {
  if (!url.value) {
    root.value = null
    return
  }
  const r = await api.liveChannels(url.value, fresh)
  root.value = r.root
  if (r.url) url.value = r.url
}

async function boot(fresh = false): Promise<void> {
  loading.value = true
  bootErr.value = ''
  try {
    sources.value = await api.liveSources().catch(() => [])
    const u = (await api.liveUrl()).url
    url.value = u
    if (!u) {
      root.value = null
      return
    }
    await fetchChannels(fresh)
    if (root.value) {
      sel1.value = root.value.children.length > 0 ? 0 : -1
      sel2.value = -1
      sel3.value = -1
      selFav.value = false
    }
  } catch (e) {
    bootErr.value = '直播源加载失败：' + humanizeApiError(e)
  } finally {
    loading.value = false
  }
}

function autoPlay(): void {
  const all = allChannels.value
  if (all.length === 0) return
  setPlaylist(all, 0)
  playCurrent()
}

async function reloadChannels(): Promise<void> {
  if (!url.value) return
  deadSet.value = new Set()
  failedUrls.clear()
  playlist.value = []
  idx.value = 0
  curName.value = ''
  curNum.value = ''
  curLogo.value = ''
  destroyPlayer()
  await boot(true)
  if (root.value) autoPlay()
}

function toSettings(): void {
  router.push('/settings')
}

/**
 * 切后台/锁屏：直播不能续播，直接放掉播放器；回来重新走一遍「探活 → 起播」。
 *
 * 回来时如果不重新探活、直接拿上次的地址硬起，源站这会儿刚好抽风就会
 * 一直黑屏且不报错（视频元素没 src 也没有 error 事件），用户看到的就是
 * 「什么提示都没有的黑屏」。走 resolveAndPlay 至少会先出「连接频道…」，
 * 起不来还有明确的换台/换源入口。
 */
function onVisibility(): void {
  if (document.hidden) {
    destroyPlayer()
  } else if (!errMsg.value && !loading.value && playlist.value.length > 0) {
    resolveAndPlay()
  }
}

function onWindowResize() {
  if (drawer.value) measureChList()
}

onMounted(async () => {
  window.addEventListener('keydown', onKey)
  window.addEventListener('resize', onWindowResize)
  document.addEventListener('visibilitychange', onVisibility)
  // 用 Esc / 手势退出全屏时按钮图标要跟着变，所以四个前缀事件都订阅
  offFsListener = onFullscreenChange(syncFs)
  syncFs()

  await boot()
  loadFavs()
  loadPrefsAndEpg()
  if (root.value) autoPlay()

  if (allChannels.value.length > 0) {
    // 手机没有实体键盘，别提示 ←→ 换台
    const narrow = window.innerWidth <= 720
    hint.value = narrow ? '点画面打开频道列表' : '点画面打开频道列表 · ← → 换台'
    hintTimer = window.setTimeout(() => {
      hint.value = ''
      hintTimer = 0
    }, 5200)
  }
})

onUnmounted(() => {
  closed = true
  playToken++
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('resize', onWindowResize)
  document.removeEventListener('visibilitychange', onVisibility)
  if (offFsListener) {
    offFsListener()
    offFsListener = null
  }
  if (fsOn.value) void exitFullscreen()
  if (hudTimer) clearTimeout(hudTimer)
  if (numTimer) clearTimeout(numTimer)
  if (hintTimer) clearTimeout(hintTimer)
  destroyPlayer()
  const v = videoEl.value
  if (v) {
    try {
      v.removeAttribute('src')
      v.load()
    } catch {
      /* ignore */
    }
  }
})
</script>

<template>
  <div ref="liveEl" class="live">
    <!-- 播放画面 -->
    <video
      ref="videoEl"
      class="stage"
      playsinline
      webkit-playsinline
      @playing="onPlaying"
      @waiting="onWaiting"
      @stalled="onWaiting"
      @pause="playing = false"
      @error="onPlayFail"
    ></video>

    <!-- 点画面开/关抽屉 -->
    <div class="stage-hit" @click="toggleDrawer"></div>

    <!-- 首次进入的引导 -->
    <transition name="fade">
      <div v-if="hint" class="hint-bar">{{ hint }}</div>
    </transition>

    <!-- 加载 / 错误 / 空态 -->
    <div v-if="loading" class="overlay center">
      <span class="spinner"></span>
      <p class="overlay-text">正在加载直播源…</p>
    </div>
    <div v-else-if="bootErr" class="overlay center">
      <p class="overlay-text">{{ bootErr }}</p>
      <button class="porcelain-btn" @click="boot()">重试</button>
    </div>
    <div v-else-if="!url" class="overlay center">
      <p class="overlay-text">还没有直播源</p>
      <p class="overlay-sub">去「设置 → 订阅」导入，或手动填写直播源地址</p>
      <div class="overlay-actions">
        <button class="porcelain-btn" @click="toSettings">去设置</button>
        <button class="ghost-btn" @click="goBack">返回</button>
      </div>
    </div>
    <div v-else-if="errMsg" class="overlay center">
      <p class="overlay-text">{{ errMsg }}</p>
      <div class="overlay-actions">
        <button class="porcelain-btn" @click="retry">重试</button>
        <button class="ghost-btn" @click="drawer = true">选台</button>
      </div>
    </div>
    <div v-else-if="resolving" class="overlay center pass">
      <span class="spinner"></span>
      <p class="overlay-text">连接频道…</p>
    </div>
    <div v-else-if="buffering" class="overlay center pass">
      <span class="spinner"></span>
    </div>

    <!-- 自动播放被拦：给一个明确的播放入口 -->
    <div v-if="blocked && !errMsg" class="overlay center">
      <button class="porcelain-btn big" @click="resumePlay">▶ 点击播放</button>
    </div>

    <!-- 换台 HUD -->
    <transition name="hud">
      <div v-if="hudOn && !drawer && !errMsg && !blocked" class="hud">
        <span class="hud-num">{{ hudNum }}</span>
        <span v-if="hudLogo" class="hud-logo">
          <img :src="hudLogo" alt="" @error="hudLogo = ''" />
        </span>
        <div class="hud-body">
          <div class="hud-title">
            <span class="hud-name">{{ hudName }}</span>
            <span v-if="playing" class="hud-live">●</span>
          </div>
          <div v-if="hudEpg" class="hud-epg">正在播出：{{ hudEpg }}</div>
          <div v-else-if="buffering" class="hud-epg">缓冲中…</div>
          <div v-if="hudStop > 0" class="hud-track"><i :style="{ width: hudPct + '%' }"></i></div>
        </div>
      </div>
    </transition>

    <!-- 数字键 OSD -->
    <transition name="fade">
      <div v-if="numpad" class="numpad">
        <b>{{ numpad }}</b>
        <span>{{ numpadName ? numpadName + ' · OK 切台' : '未匹配频道' }}</span>
      </div>
    </transition>

    <!-- 右下角工具：静音 / 全屏 -->
    <div class="corner-tools">
      <button
        v-if="curName && !errMsg"
        class="round-btn"
        :title="muted ? '开启声音' : '静音'"
        :aria-label="muted ? '开启声音' : '静音'"
        @click.stop="toggleMute"
      >
        <svg v-if="!muted" viewBox="0 0 24 24" width="20" height="20" fill="none" aria-hidden="true">
          <path d="M4 9v6h4l5 4V5L8 9H4z" fill="currentColor" />
          <path d="M16.5 8.5a5 5 0 010 7M19 6a8.5 8.5 0 010 12" stroke="currentColor"
            stroke-width="1.8" stroke-linecap="round" />
        </svg>
        <svg v-else viewBox="0 0 24 24" width="20" height="20" fill="none" aria-hidden="true">
          <path d="M4 9v6h4l5 4V5L8 9H4z" fill="currentColor" />
          <path d="M16 9l5 6M21 9l-5 6" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
        </svg>
      </button>
      <button
        class="round-btn"
        :title="fsOn ? '退出全屏 (F)' : '全屏 (F)'"
        :aria-label="fsOn ? '退出全屏' : '全屏'"
        @click.stop="toggleFs"
      >
        <svg v-if="!fsOn" viewBox="0 0 24 24" width="20" height="20" fill="none" aria-hidden="true">
          <path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" stroke="currentColor"
            stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
        <svg v-else viewBox="0 0 24 24" width="20" height="20" fill="none" aria-hidden="true">
          <path d="M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5" stroke="currentColor"
            stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </button>
    </div>

    <!-- 抽屉 -->
    <div v-if="drawer" class="drawer-scrim" @click="drawer = false"></div>
    <transition name="drawer">
      <aside v-if="drawer" ref="drawerEl" class="drawer" @click.stop>
        <header class="d-head">
          <span class="d-title">直播频道</span>
          <span v-if="curName" class="d-current">{{ curNum }} · {{ curName }}</span>
          <button class="d-link" @click="goBack">返回</button>
          <button class="d-close" aria-label="关闭" @click="drawer = false">✕</button>
        </header>

        <div class="d-tools">
          <button class="tool-btn" :class="{ on: speedOpen }" @click="openSpeed">换源</button>
          <button class="tool-btn" :class="{ on: checking }" @click="checkChannels">
            {{ checking ? '停止' : '检测' }}
          </button>
          <button class="tool-btn" @click="reloadChannels">刷新</button>
          <!-- 始终显示：未配置 EPG 时点进去就是地址编辑页。
               之前只在 epgOn || epgUrl 时显示，导致永远没有入口首次配置。 -->
          <button class="tool-btn" :class="{ on: epgOpen }" @click="openEpg">
            节目单
          </button>
        </div>

        <div class="d-search">
          <input v-model="kw" type="search" placeholder="搜索频道名" />
          <button v-if="kw" class="mini-btn" @click="kw = ''">清除</button>
        </div>

        <div class="d-crumb">
          <span class="d-crumb-text">{{ crumb() }}</span>
          <span class="d-count">{{ chCount }} 台</span>
        </div>

        <div class="d-body">
          <!-- 分组树（宽屏 / 横屏） -->
          <nav class="tree">
            <button class="tree-row" :class="{ on: selFav }" @click="pickFav">
              <span>★ 收藏</span><i v-if="favs.length">{{ favs.length }}</i>
            </button>
            <button class="tree-row" :class="{ on: !selFav && sel1 < 0 }" @click="pick1(-1)">
              <span>全部频道</span><i>{{ root?.count || 0 }}</i>
            </button>
            <template v-for="(g, i) in l1" :key="'g' + i">
              <button class="tree-row" :class="{ on: isSel1(i) }" @click="pick1(i)">
                <span>{{ g.name }}</span><i>{{ g.count }}</i>
              </button>
              <template v-if="sel1 === i">
                <button
                  v-for="(s, j) in g.children"
                  :key="'s' + j"
                  class="tree-row lv1"
                  :class="{ on: isSel2(j) }"
                  @click="pick2(j)"
                >
                  <span>{{ s.name }}</span><i>{{ s.count }}</i>
                </button>
                <template v-if="sel2 >= 0">
                  <button
                    v-for="(t, k) in l3"
                    :key="'t' + k"
                    class="tree-row lv2"
                    :class="{ on: isSel3(k) }"
                    @click="pick3(k)"
                  >
                    <span>{{ t.name }}</span><i>{{ t.count }}</i>
                  </button>
                </template>
              </template>
            </template>
          </nav>

          <!-- 竖屏：横向分组胶囊（不占竖直空间） -->
          <div class="chips-wrap">
            <div class="chips">
              <button class="chip" :class="{ on: selFav }" @click="pickFav">
                ★ 收藏<span v-if="favs.length" class="chip-n">{{ favs.length }}</span>
              </button>
              <button class="chip" :class="{ on: !selFav && sel1 < 0 }" @click="pick1(-1)">
                全部<span class="chip-n">{{ root?.count || 0 }}</span>
              </button>
              <button
                v-for="(g, i) in l1"
                :key="'c' + i"
                class="chip"
                :class="{ on: selFav === false && sel1 === i && sel2 < 0 }"
                @click="pick1(i)"
              >
                {{ g.name }}<span class="chip-n">{{ g.count }}</span>
              </button>
            </div>
            <div v-if="sel1 >= 0 && l2.length > 0" class="chips sub">
              <button class="chip sm" :class="{ on: sel2 < 0 }" @click="pick2(-1)">全部</button>
              <button
                v-for="(s, j) in l2"
                :key="'cs' + j"
                class="chip sm"
                :class="{ on: isSel2(j) }"
                @click="pick2(j)"
              >
                {{ s.name }}
              </button>
            </div>
          </div>

          <!-- 频道列表（纵向行） -->
          <div ref="chListEl" class="ch-list" @scroll.passive="onChScroll">
            <div v-if="chCount === 0" class="ch-empty">
              {{
                selFav && !kw.trim()
                  ? '还没有收藏频道'
                  : kw.trim()
                    ? `没有匹配「${kw.trim()}」的频道`
                    : '这个分组没有频道'
              }}
            </div>
            <div v-else class="ch-spacer" :style="{ height: chCount * chRowH + 'px' }">
              <div
                v-for="v in visibleChannels"
                :key="v.ch.name + v.ch.url"
                class="ch"
                :style="{ top: v.index * chRowH + 'px' }"
                :class="{ cur: v.ch.name === curName, dead: isDead(v.ch) }"
                role="button"
                tabindex="0"
                @click="tapChannel(v.ch)"
                @keydown.enter="tapChannel(v.ch)"
              >
                <span class="ch-idx">{{ v.index + 1 }}</span>
                <span class="ch-logo">
                  <span class="ch-ph">{{ v.ch.name.slice(0, 1) }}</span>
                  <img v-if="v.ch.logo" :src="imgUrl(v.ch.logo)" alt="" loading="lazy" />
                </span>
                <span class="ch-main" :title="v.ch.name + (epgLine(v.ch.name) ? ' · ' + epgLine(v.ch.name) : '')">
                  <span class="ch-name">{{ v.ch.name }}</span>
                  <span v-if="epgLine(v.ch.name)" class="ch-epg">{{ epgLine(v.ch.name) }}</span>
                </span>
                <span v-if="v.ch.urls && v.ch.urls.length > 1" class="ch-lines">{{ v.ch.urls.length }} 线</span>
                <button
                  class="ch-fav"
                  :class="{ on: isFav(v.ch) }"
                  :title="isFav(v.ch) ? '取消收藏' : '收藏频道'"
                  @click.stop="toggleFav(v.ch)"
                >
                  {{ isFav(v.ch) ? '★' : '☆' }}
                </button>
                <span v-if="v.ch.name === curName" class="ch-dot">●</span>
              </div>
            </div>
          </div>
        </div>
      </aside>
    </transition>

    <!-- 测速排行面板 -->
    <transition name="panel">
      <div v-if="speedOpen" class="panel-scrim" @click="speedOpen = false">
        <section class="panel speed-panel" @click.stop>
          <header class="p-head">
            <div>
              <h3>直播源测速排行</h3>
              <p class="p-sub">
                {{ testing ? `测速中 ${testProgress}` : '可播率 70% + 响应速度 30% 综合排序' }}
              </p>
            </div>
            <div class="p-actions">
              <button class="tool-btn" :class="{ on: false }" :disabled="testing" @click="runSpeed">
                {{ testing ? '测速中…' : '重新测速' }}
              </button>
              <button class="tool-btn" @click="speedOpen = false">关闭</button>
            </div>
          </header>

          <div class="p-list">
            <div v-if="scores.length === 0" class="p-empty">还没有可测的直播源</div>
            <div v-for="(sc, i) in scores" :key="sc.url + '_' + sc.score + '_' + sc.state" class="src-row">
              <span class="src-rank" :class="{ top: i === 0 && sc.ok }">{{ i + 1 }}</span>
              <div class="src-main">
                <div class="src-name">
                  {{ sc.name }}
                  <span v-if="sc.url === url" class="src-tag">使用中</span>
                  <span v-else-if="i === 0 && sc.ok && !testing" class="src-tag rec">推荐</span>
                </div>
                <div class="src-state" :class="{ fail: !sc.ok && sc.state && sc.state !== '待测' && sc.state !== '排队中' }">
                  {{ sc.state || '待测' }}
                  <span v-if="sc.ok" class="src-score">· {{ sc.score }} 分</span>
                </div>
              </div>
              <span class="src-ms">{{ sc.ok ? sc.ms + 'ms' : '—' }}</span>
              <button
                class="tool-btn"
                :class="{ on: sc.url === url }"
                :disabled="testing"
                @click="useSource(sc)"
              >
                {{ sc.url === url ? '当前' : '使用' }}
              </button>
            </div>
          </div>
        </section>
      </div>
    </transition>

    <!-- 节目单面板 -->
    <transition name="panel">
      <div v-if="epgOpen" class="panel-scrim" @click="epgOpen = false">
        <section class="panel epg-panel" @click.stop>
          <header class="p-head">
            <div>
              <h3>今日节目单</h3>
              <p class="p-sub">
                <template v-if="epgRefreshing">正在整理节目单… {{ epgTotal }} 台</template>
                <template v-else>
                  {{ epgAt ? '更新于 ' + epgAt : '节目单已加载' }} · 已匹配
                  {{ epgMatched }} / {{ epgTotal }} 台
                </template>
              </p>
            </div>
            <div class="p-actions">
              <button class="tool-btn" :disabled="epgRefreshing" @click="loadEpg(true)">刷新</button>
              <button class="tool-btn" @click="closePanels">✕</button>
            </div>
          </header>

          <div class="d-search">
            <input v-model="epgKw" type="search" placeholder="搜台名或节目名" />
            <button v-if="epgKw" class="mini-btn" @click="epgKw = ''">清除</button>
          </div>

          <div class="epg-list">
            <div v-if="epgRows.length === 0" class="p-empty">当前分组没有可显示的节目</div>
            <template v-for="r in epgRows" :key="'epg' + r.ch.url">
              <div class="epg-row" :class="{ cur: r.ch.name === curName }">
                <div class="epg-row-main" role="button" tabindex="0" @click="jumpFromEpg(r.ch)">
                  <span class="epg-ch">{{ r.ch.name }}</span>
                  <span class="epg-now-text">
                    {{ r.brief?.now ? r.brief.now.title : '暂无节目信息' }}
                  </span>
                  <span v-if="r.brief?.now" class="epg-time">{{ hhmm(r.brief.now.start) }}-{{ hhmm(r.brief.now.stop) }}</span>
                </div>
                <div class="epg-row-sub">
                  <span class="epg-next">{{ epgNextLine(r.ch.name) }}</span>
                  <button
                    class="mini-btn"
                    :class="{ on: epgDetailName === r.ch.name }"
                    @click="toggleEpgDetail(r.ch)"
                  >
                    {{ epgDetailName === r.ch.name ? '收起' : '详情' }}
                  </button>
                </div>
                <div v-if="epgDetailName === r.ch.name" class="epg-detail">
                  <div v-if="epgDetailLoading" class="p-empty">正在加载…</div>
                  <div v-else-if="!epgDetail || epgDetail.programs.length === 0" class="p-empty">
                    没有这一台的节目单
                  </div>
                  <div v-else class="epg-detail-list">
                    <div v-for="(p, pi) in epgDetail.programs.slice(0, 80)" :key="pi" class="epg-prog">
                      <span class="epg-prog-time">{{ hhmm(p.start) }}</span>
                      <span class="epg-prog-name">{{ p.title }}</span>
                    </div>
                  </div>
                </div>
              </div>
            </template>
          </div>

          <div class="epg-foot">
            <button class="mini-btn" @click="epgEditUrl = !epgEditUrl">
              {{ epgEditUrl ? '收起 EPG 设置' : 'EPG 地址' }}
            </button>
            <template v-if="epgEditUrl">
              <input
                v-model="epgUrl"
                class="epg-url-input"
                type="url"
                placeholder="XMLTV 地址，如 https://…/epg.xml"
                @keydown.enter="saveEpgUrl"
              />
              <button class="tool-btn" @click="saveEpgUrl">保存</button>
            </template>
          </div>
        </section>
      </div>
    </transition>
  </div>
</template>

<style scoped>
/* ==========================================================================
   直播页专用设计令牌 —— SwiftTV 的 Obsidian Crystal & Porcelain Luminance
   对应鸿蒙版 common/LiveTheme.ets 的 LT 常量，逐项取值：
   纯无彩色暗色水晶表面 + 瓷器白聚焦，零黄/金/米色。
   直播页固定深色（铺在视频上），不跟随全站浅色主题。
   ========================================================================== */
.live {
  --lt-canvas: #07090d;
  --lt-ink: #f6f8fc;
  --lt-ink-on-porcelain: #0a0d13;
  --lt-muted: rgba(228, 235, 246, 0.66);
  --lt-subtle: rgba(224, 232, 245, 0.41);
  --lt-porcelain: #f3f6fb;
  --lt-sage: #3ec482;
  --lt-danger: #f27474;
  --lt-panel-frost: rgba(16, 20, 28, 0.94);
  --lt-row-idle: rgba(244, 248, 255, 0.12);
  --lt-row-hover: rgba(244, 248, 255, 0.18);
  --lt-rim-hi: rgba(237, 242, 255, 0.18);
  --lt-divider: rgba(255, 255, 255, 0.14);
  --lt-panel-radius: 24px;
  --lt-card-radius: 18px;
  --lt-row-radius: 13px;

  position: fixed;
  inset: 0;
  z-index: 1;
  overflow: hidden;
  background: #000;
  color: var(--lt-ink);
  font-family: -apple-system, BlinkMacSystemFont, 'HarmonyOS Sans', 'PingFang SC',
    'Microsoft YaHei', sans-serif;
  -webkit-tap-highlight-color: transparent;
}
.live :focus-visible {
  outline: 2px solid var(--lt-porcelain);
  outline-offset: 2px;
  border-radius: 6px;
}

/* ===== 画面 ===== */
.stage {
  position: absolute;
  inset: 0;
  z-index: 0;
  width: 100%;
  height: 100%;
  object-fit: contain;
  background: #000;
  display: block;
}
.stage-hit {
  position: absolute;
  inset: 0;
  z-index: 1;
  cursor: pointer;
}

/* ===== 通用控件 ===== */
.porcelain-btn,
.ghost-btn,
.tool-btn,
.mini-btn {
  font-family: inherit;
  cursor: pointer;
  user-select: none;
  transition: background 0.16s ease-out, color 0.16s ease-out, opacity 0.16s;
}
.porcelain-btn {
  height: 42px;
  padding: 0 24px;
  border: none;
  border-radius: var(--lt-row-radius);
  background: var(--lt-porcelain);
  color: var(--lt-ink-on-porcelain);
  font-size: 15px;
  font-weight: 600;
}
.porcelain-btn:hover {
  background: #fff;
}
.porcelain-btn.big {
  height: 52px;
  padding: 0 30px;
  font-size: 17px;
}
.ghost-btn {
  height: 42px;
  padding: 0 22px;
  border: 1px solid var(--lt-rim-hi);
  border-radius: var(--lt-row-radius);
  background: transparent;
  color: var(--lt-ink);
  font-size: 15px;
}
.ghost-btn:hover {
  background: var(--lt-row-idle);
}
.tool-btn {
  height: 32px;
  padding: 0 12px;
  border: none;
  border-radius: var(--lt-row-radius);
  background: var(--lt-row-idle);
  color: var(--lt-ink);
  font-size: 13px;
  white-space: nowrap;
}
.tool-btn:hover:not(:disabled) {
  background: var(--lt-row-hover);
}
.tool-btn.on {
  background: var(--lt-porcelain);
  color: var(--lt-ink-on-porcelain);
  font-weight: 600;
}
.tool-btn:disabled {
  opacity: 0.45;
  cursor: default;
}
.mini-btn {
  height: 26px;
  padding: 0 10px;
  border: none;
  border-radius: 9px;
  background: var(--lt-row-idle);
  color: var(--lt-muted);
  font-size: 12px;
}
.mini-btn:hover,
.mini-btn.on {
  background: var(--lt-porcelain);
  color: var(--lt-ink-on-porcelain);
}

/* ===== 加载 / 错误浮层 ===== */
.overlay {
  position: absolute;
  inset: 0;
  z-index: 5;
  background: rgba(7, 9, 13, 0.42);
}
.overlay.pass {
  pointer-events: none;
  background: rgba(7, 9, 13, 0.22);
}
.overlay.center {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 14px;
  padding: 24px;
  text-align: center;
}
.overlay-text {
  margin: 0;
  max-width: 70%;
  font-size: 16px;
  line-height: 1.5;
  color: var(--lt-ink);
}
.overlay-sub {
  margin: -6px 0 0;
  font-size: 13px;
  color: var(--lt-muted);
}
.overlay-actions {
  display: flex;
  gap: 10px;
}
.spinner {
  width: 40px;
  height: 40px;
  border-radius: 50%;
  border: 3px solid rgba(243, 246, 251, 0.22);
  border-top-color: var(--lt-porcelain);
  animation: lt-spin 0.9s linear infinite;
}
@keyframes lt-spin {
  to {
    transform: rotate(360deg);
  }
}

/* ===== 首次进入引导 ===== */
.hint-bar {
  position: absolute;
  /* PWA 全屏时顶部/底部要避开刘海与手势条 */
  top: calc(26px + env(safe-area-inset-top, 0px));
  left: 50%;
  transform: translateX(-50%);
  z-index: 10;
  padding: 9px 18px;
  border-radius: 999px;
  background: rgba(14, 18, 26, 0.82);
  border: 1px solid var(--lt-rim-hi);
  backdrop-filter: blur(16px);
  font-size: 13px;
  color: var(--lt-muted);
  white-space: nowrap;
}

/* ===== 换台 HUD ===== */
.hud {
  position: absolute;
  left: 50%;
  bottom: calc(28px + env(safe-area-inset-bottom, 0px));
  transform: translateX(-50%);
  z-index: 10;
  width: min(480px, 88vw);
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 18px;
  border-radius: var(--lt-card-radius);
  background: rgba(14, 18, 26, 0.82);
  border: 1px solid var(--lt-rim-hi);
  backdrop-filter: blur(18px);
  box-shadow: 0 18px 40px rgba(0, 0, 0, 0.45);
  pointer-events: none;
}
.hud-num {
  min-width: 44px;
  font-size: 18px;
  color: var(--lt-subtle);
  font-variant-numeric: tabular-nums;
}
.hud-logo {
  width: 56px;
  height: 34px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
}
.hud-logo img {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
}
.hud-body {
  flex: 1;
  min-width: 0;
}
.hud-title {
  display: flex;
  align-items: center;
  gap: 6px;
}
.hud-name {
  font-size: 18px;
  font-weight: 700;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.hud-live {
  font-size: 12px;
  color: var(--lt-sage);
}
.hud-epg {
  margin-top: 4px;
  font-size: 12px;
  color: var(--lt-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.hud-track {
  margin-top: 8px;
  height: 2px;
  border-radius: 2px;
  background: rgba(255, 255, 255, 0.16);
  overflow: hidden;
}
.hud-track i {
  display: block;
  height: 100%;
  background: var(--lt-porcelain);
  border-radius: 2px;
  transition: width 0.4s ease-out;
}

/* ===== 数字键 OSD ===== */
.numpad {
  position: absolute;
  top: 32px;
  right: 32px;
  z-index: 10;
  pointer-events: none;
  display: flex;
  align-items: baseline;
  gap: 12px;
  padding: 10px 16px;
  border-radius: var(--lt-card-radius);
  background: rgba(14, 18, 26, 0.82);
  border: 1px solid var(--lt-rim-hi);
  backdrop-filter: blur(18px);
}
.numpad b {
  font-size: 24px;
  font-variant-numeric: tabular-nums;
}
.numpad span {
  font-size: 13px;
  color: var(--lt-muted);
}

/* ===== 右下角工具：静音 / 全屏 ===== */
.corner-tools {
  position: absolute;
  right: calc(22px + env(safe-area-inset-right, 0px));
  bottom: calc(24px + env(safe-area-inset-bottom, 0px));
  z-index: 10;
  display: flex;
  align-items: center;
  gap: 10px;
}
.round-btn {
  width: 40px;
  height: 40px;
  display: grid;
  place-items: center;
  border: 1px solid var(--lt-rim-hi);
  border-radius: 50%;
  background: rgba(14, 18, 26, 0.72);
  color: var(--lt-ink);
  cursor: pointer;
  backdrop-filter: blur(14px);
  transition: background 0.16s;
}
.round-btn:hover {
  background: var(--lt-row-hover);
}

/* 原生全屏下再兜一层：部分内核里 :fullscreen 元素的尺寸不会自动铺满 */
.live:fullscreen {
  width: 100vw;
  height: 100vh;
}

/* ===== 抽屉 ===== */
.drawer-scrim {
  position: absolute;
  inset: 0;
  z-index: 20;
  background: rgba(0, 0, 0, 0.32);
}
.drawer {
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  z-index: 21;
  width: min(520px, 94vw);
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 16px;
  padding-left: calc(16px + env(safe-area-inset-left, 0px));
  background: var(--lt-panel-frost);
  border-right: 1px solid var(--lt-rim-hi);
  border-radius: 0 var(--lt-panel-radius) var(--lt-panel-radius) 0;
  backdrop-filter: blur(22px) saturate(120%);
  box-shadow: 0 0 60px rgba(0, 0, 0, 0.5);
}
.d-head {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 30px;
}
.d-title {
  font-size: 19px;
  font-weight: 700;
}
.d-current {
  flex: 1;
  min-width: 0;
  font-size: 12px;
  color: var(--lt-subtle);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.d-link,
.d-close {
  border: none;
  background: transparent;
  color: var(--lt-muted);
  font-family: inherit;
  font-size: 13px;
  padding: 6px 8px;
  border-radius: 9px;
  cursor: pointer;
  flex-shrink: 0;
}
.d-link:hover,
.d-close:hover {
  background: var(--lt-row-idle);
  color: var(--lt-ink);
}
.d-link {
  margin-left: auto;
}
.d-tools {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
}
.d-search {
  display: flex;
  gap: 6px;
  align-items: center;
}
.d-search input,
.epg-url-input {
  flex: 1;
  min-width: 0;
  height: 36px;
  padding: 0 12px;
  border-radius: var(--lt-row-radius);
  border: 1px solid transparent;
  background: var(--lt-row-idle);
  color: var(--lt-ink);
  font-family: inherit;
  font-size: 13px;
  outline: none;
}
.d-search input::placeholder,
.epg-url-input::placeholder {
  color: var(--lt-subtle);
}
.d-search input:focus,
.epg-url-input:focus {
  border-color: var(--lt-rim-hi);
  background: rgba(244, 248, 255, 0.16);
}
.d-crumb {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 12px;
  color: var(--lt-subtle);
}
.d-crumb-text {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.d-count {
  flex-shrink: 0;
}
.d-body {
  flex: 1;
  min-height: 0;
  display: flex;
  gap: 10px;
}

/* 分组树 */
.tree {
  width: 36%;
  min-width: 0;
  overflow-y: auto;
  padding-right: 4px;
}
.tree-row {
  width: 100%;
  min-height: 38px;
  margin-bottom: 3px;
  padding: 0 10px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  border: none;
  border-radius: var(--lt-row-radius);
  background: transparent;
  color: var(--lt-muted);
  font-family: inherit;
  font-size: 14px;
  text-align: left;
  cursor: pointer;
  transition: background 0.16s ease-out, color 0.16s ease-out;
}
.tree-row.lv1 {
  min-height: 34px;
  padding-left: 20px;
  font-size: 13px;
}
.tree-row.lv2 {
  min-height: 30px;
  padding-left: 30px;
  font-size: 12px;
}
.tree-row span {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.tree-row i {
  font-style: normal;
  font-size: 11px;
  color: var(--lt-subtle);
  flex-shrink: 0;
}
.tree-row:hover {
  background: var(--lt-row-idle);
  color: var(--lt-ink);
}
.tree-row.on {
  background: var(--lt-porcelain);
  color: var(--lt-ink-on-porcelain);
  font-weight: 600;
}
.tree-row.on i {
  color: rgba(10, 13, 19, 0.55);
}

/* 竖屏分组胶囊（宽屏隐藏） */
.chips-wrap {
  display: none;
}
.chips {
  display: flex;
  gap: 6px;
  overflow-x: auto;
  padding-bottom: 4px;
  scrollbar-width: none;
}
.chips::-webkit-scrollbar {
  display: none;
}
.chip {
  flex-shrink: 0;
  height: 30px;
  padding: 0 12px;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  border: none;
  border-radius: 999px;
  background: var(--lt-row-idle);
  color: var(--lt-ink);
  font-family: inherit;
  font-size: 13px;
  white-space: nowrap;
  cursor: pointer;
}
.chip.sm {
  height: 26px;
  font-size: 12px;
}
.chip-n {
  font-size: 10px;
  color: var(--lt-subtle);
}
.chip:hover {
  background: var(--lt-row-hover);
}
.chip.on {
  background: var(--lt-porcelain);
  color: var(--lt-ink-on-porcelain);
  font-weight: 600;
}
.chip.on .chip-n {
  color: rgba(10, 13, 19, 0.55);
}
.chips.sub {
  margin-top: 4px;
}

/* 频道行 */
.ch-list {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
  padding-right: 2px;
}
.ch-spacer {
  position: relative;
  width: 100%;
}
.ch {
  position: absolute;
  left: 0;
  right: 0;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 48px;
  padding: 0 8px;
  border-radius: var(--lt-row-radius);
  cursor: pointer;
  transition: background 0.16s ease-out;
  /* 窗口化后只渲染可视区附近的行；content-visibility 仍能帮上首帧 */
  content-visibility: auto;
  contain-intrinsic-size: auto 48px;
}
.ch:hover {
  background: var(--lt-row-idle);
}
.ch.cur {
  background: var(--lt-porcelain);
}
.ch.cur .ch-idx {
  color: #1f7a4d;
}
.ch.cur .ch-name {
  color: var(--lt-ink-on-porcelain);
  font-weight: 600;
}
.ch.cur .ch-epg,
.ch.cur .ch-lines {
  color: rgba(10, 13, 19, 0.55);
}
/* 当前行是瓷器白底，星标不能再沿用浅色令牌（否则白底白星看不见） */
.ch.cur .ch-fav {
  color: rgba(10, 13, 19, 0.4);
}
.ch.cur .ch-fav.on {
  color: #1f7a4d;
}
.ch.dead {
  color: var(--lt-danger);
}
.ch.dead .ch-name {
  color: var(--lt-danger);
  text-decoration: line-through;
}
.ch-idx {
  width: 26px;
  flex-shrink: 0;
  text-align: center;
  font-size: 12px;
  color: var(--lt-subtle);
  font-variant-numeric: tabular-nums;
}
.ch-logo {
  position: relative;
  width: 44px;
  height: 26px;
  flex-shrink: 0;
  border-radius: 4px;
  overflow: hidden;
  background: var(--lt-row-idle);
  display: grid;
  place-items: center;
}
.ch-logo img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: contain;
}
.ch-ph {
  font-size: 12px;
  color: var(--lt-subtle);
}
.ch-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.ch-name {
  font-size: 14px;
  color: var(--lt-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ch-epg {
  font-size: 10px;
  color: var(--lt-subtle);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ch-lines {
  flex-shrink: 0;
  font-size: 10px;
  color: var(--lt-subtle);
}
.ch-fav {
  width: 30px;
  height: 30px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
  border: none;
  border-radius: 50%;
  background: transparent;
  color: var(--lt-subtle);
  font-size: 15px;
  cursor: pointer;
}
.ch-fav:hover {
  background: var(--lt-row-idle);
  color: var(--lt-ink);
}
.ch-fav.on {
  color: var(--lt-sage);
}
.ch-dot {
  flex-shrink: 0;
  margin-left: 2px;
  font-size: 9px;
  color: var(--lt-sage);
}
.ch-empty {
  padding: 44px 16px;
  text-align: center;
  font-size: 14px;
  color: var(--lt-muted);
}

/* 细滚动条 */
.tree::-webkit-scrollbar,
.ch-list::-webkit-scrollbar,
.p-list::-webkit-scrollbar,
.epg-list::-webkit-scrollbar,
.epg-detail-list::-webkit-scrollbar {
  width: 6px;
}
.tree::-webkit-scrollbar-thumb,
.ch-list::-webkit-scrollbar-thumb,
.p-list::-webkit-scrollbar-thumb,
.epg-list::-webkit-scrollbar-thumb,
.epg-detail-list::-webkit-scrollbar-thumb {
  background: rgba(244, 248, 255, 0.2);
  border-radius: 3px;
}
.tree::-webkit-scrollbar-track,
.ch-list::-webkit-scrollbar-track,
.p-list::-webkit-scrollbar-track,
.epg-list::-webkit-scrollbar-track,
.epg-detail-list::-webkit-scrollbar-track {
  background: transparent;
}

/* ===== 面板（测速 / 节目单） ===== */
.panel-scrim {
  position: absolute;
  inset: 0;
  z-index: 30;
  background: rgba(0, 0, 0, 0.42);
}
.panel {
  position: absolute;
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 18px;
  background: var(--lt-canvas);
  border: 1px solid var(--lt-rim-hi);
  box-shadow: 0 26px 70px rgba(0, 0, 0, 0.6);
}
.speed-panel {
  left: 50%;
  top: 50%;
  transform: translate(-50%, -50%);
  width: min(660px, 92vw);
  height: min(78vh, 640px);
  border-radius: var(--lt-panel-radius);
}
.epg-panel {
  left: 0;
  top: 0;
  bottom: 0;
  width: min(560px, 94vw);
  border-radius: 0 var(--lt-panel-radius) var(--lt-panel-radius) 0;
}
.p-head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}
.p-head h3 {
  margin: 0;
  font-size: 18px;
  font-weight: 700;
}
.p-sub {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--lt-subtle);
}
.p-actions {
  margin-left: auto;
  display: flex;
  gap: 6px;
  flex-shrink: 0;
}
.p-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
}
.p-empty {
  padding: 32px 12px;
  text-align: center;
  font-size: 13px;
  color: var(--lt-muted);
}

/* 测速行 */
.src-row {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 54px;
  padding: 6px 8px;
  border-radius: var(--lt-row-radius);
  border-bottom: 1px solid var(--lt-divider);
}
.src-row:last-child {
  border-bottom: none;
}
.src-row:hover {
  background: var(--lt-row-idle);
}
.src-rank {
  width: 22px;
  flex-shrink: 0;
  text-align: center;
  font-size: 13px;
  color: var(--lt-subtle);
  font-variant-numeric: tabular-nums;
}
.src-rank.top {
  color: var(--lt-sage);
  font-weight: 700;
}
.src-main {
  flex: 1;
  min-width: 0;
}
.src-name {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  color: var(--lt-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.src-tag {
  flex-shrink: 0;
  font-size: 10px;
  padding: 1px 6px;
  border-radius: 4px;
  color: var(--lt-sage);
  border: 1px solid var(--lt-sage);
}
.src-tag.rec {
  color: var(--lt-porcelain);
  border-color: var(--lt-rim-hi);
}
.src-state {
  margin-top: 2px;
  font-size: 11px;
  color: var(--lt-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.src-state.fail {
  color: var(--lt-danger);
}
.src-score {
  color: var(--lt-sage);
}
.src-ms {
  width: 56px;
  flex-shrink: 0;
  text-align: right;
  font-size: 12px;
  color: var(--lt-subtle);
  font-variant-numeric: tabular-nums;
}

/* 节目单行 */
.epg-list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
}
.epg-row {
  padding: 8px 10px;
  border-radius: var(--lt-row-radius);
  border-bottom: 1px solid var(--lt-divider);
}
.epg-row:hover {
  background: var(--lt-row-idle);
}
.epg-row.cur .epg-ch {
  color: var(--lt-sage);
}
.epg-row-main {
  display: flex;
  align-items: baseline;
  gap: 8px;
  cursor: pointer;
}
.epg-ch {
  width: 106px;
  flex-shrink: 0;
  font-size: 13px;
  color: var(--lt-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.epg-now-text {
  flex: 1;
  min-width: 0;
  font-size: 13px;
  color: var(--lt-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.epg-time {
  flex-shrink: 0;
  font-size: 11px;
  color: var(--lt-subtle);
  font-variant-numeric: tabular-nums;
}
.epg-row-sub {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 3px;
  padding-left: 114px;
}
.epg-next {
  flex: 1;
  min-width: 0;
  font-size: 11px;
  color: var(--lt-subtle);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.epg-detail {
  margin: 8px 0 2px 114px;
  padding: 8px 10px;
  border-radius: 10px;
  background: rgba(244, 248, 255, 0.06);
}
.epg-detail-list {
  max-height: 220px;
  overflow-y: auto;
}
.epg-prog {
  display: flex;
  gap: 10px;
  padding: 3px 0;
  font-size: 12px;
}
.epg-prog-time {
  flex-shrink: 0;
  width: 44px;
  color: var(--lt-subtle);
  font-variant-numeric: tabular-nums;
}
.epg-prog-name {
  min-width: 0;
  color: var(--lt-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.epg-foot {
  display: flex;
  gap: 6px;
  align-items: center;
  padding-top: 8px;
  border-top: 1px solid var(--lt-divider);
}

/* ===== 动效 ===== */
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.18s ease-out;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
.hud-enter-active,
.hud-leave-active {
  transition: opacity 0.22s ease-out, transform 0.22s ease-out;
}
.hud-enter-from,
.hud-leave-to {
  opacity: 0;
  transform: translate(-50%, 12px);
}
.drawer-enter-active,
.drawer-leave-active {
  transition: transform 0.23s cubic-bezier(0.2, 0.8, 0.2, 1), opacity 0.18s ease-out;
}
.drawer-enter-from,
.drawer-leave-to {
  transform: translateX(-100%);
  opacity: 0;
}
.panel-enter-active,
.panel-leave-active {
  transition: opacity 0.18s ease-out;
}
.panel-enter-from,
.panel-leave-to {
  opacity: 0;
}

/* ===== 窄屏（手机竖屏）===== */
@media (max-width: 720px) {
  /* 手机竖屏：抽屉只占左侧 64%（与鸿蒙版 SidebarPortrait 的 64% 一致），
     右边留出正在播的画面。整屏铺满时看不见画面，也没有空白处可以点着收起，
     只能去找右上角的 ✕，手机上很难受；现在点右侧画面 / 遮罩就能收起。
     下限 240px 保证 320px 小屏台名还能读，上限 360px 避免大屏上抽屉太宽。 */
  .drawer {
    width: clamp(240px, 64%, 360px);
    border-radius: 0 var(--lt-panel-radius) var(--lt-panel-radius) 0;
    padding: 12px;
    padding-left: calc(12px + env(safe-area-inset-left, 0px));
  }
  /* 顶栏要同时放「标题 + 返回 + 关闭」；台名在列表里已经高亮，这里让出宽度，
     否则「1/1244 · 台名」会把两个按钮挤走 */
  .d-current {
    display: none;
  }
  .d-head {
    min-height: 26px;
  }
  .d-title {
    font-size: 17px;
  }
  .tool-btn {
    height: 30px;
    padding: 0 10px;
    font-size: 12px;
  }
  .d-search input {
    height: 34px;
  }
  .chip {
    height: 28px;
    padding: 0 10px;
    font-size: 12px;
  }
  .chip.sm {
    height: 24px;
  }
  /* 频道行压紧：手机没有数字键换台，序号省掉，台标/星标缩小，宽度让给台名 */
  .ch {
    height: 46px;
    gap: 6px;
    padding: 0 6px;
  }
  .ch-idx,
  .ch-lines {
    display: none;
  }
  .ch-logo {
    width: 38px;
    height: 24px;
  }
  .ch-name {
    font-size: 13px;
  }
  .ch-epg {
    font-size: 9px;
  }
  .ch-fav {
    width: 28px;
    height: 28px;
    font-size: 14px;
  }
  .tree {
    display: none;
  }
  .chips-wrap {
    display: block;
  }
  .d-body {
    flex-direction: column;
  }
  .ch-list {
    width: 100%;
  }
  /* 窄屏右下角有「静音 + 全屏」两个按钮，HUD 不能铺满整行，
     否则胶囊会压在按钮下面（按钮比 HUD 后渲染，会盖住节目名和进度线）。 */
  .hud {
    left: 12px;
    right: calc(96px + env(safe-area-inset-right, 0px));
    bottom: calc(14px + env(safe-area-inset-bottom, 0px));
    transform: none;
    width: auto;
    padding: 10px 14px;
  }
  .hud-enter-from,
  .hud-leave-to {
    transform: translateY(12px);
  }
  .hud-num {
    min-width: 38px;
    font-size: 16px;
  }
  .hud-name {
    font-size: 16px;
  }
  .hud-epg {
    font-size: 11px;
  }
  .numpad {
    top: 16px;
    right: 16px;
    padding: 8px 12px;
  }
  .numpad b {
    font-size: 20px;
  }
  .corner-tools {
    right: calc(14px + env(safe-area-inset-right, 0px));
    bottom: calc(14px + env(safe-area-inset-bottom, 0px));
    gap: 8px;
  }
  .round-btn {
    width: 36px;
    height: 36px;
  }
  .speed-panel {
    width: 94vw;
    height: 80vh;
  }
  .epg-panel {
    width: 100%;
    border-radius: 0;
  }
  .epg-row-sub,
  .epg-detail {
    padding-left: 0;
    margin-left: 0;
  }
  .epg-time {
    display: none;
  }
  .overlay-text {
    max-width: 86%;
  }
}

/* 横屏手机：高度很低，收紧纵向留白 */
@media (max-height: 520px) and (pointer: coarse) {
  .hud {
    bottom: 12px;
    padding: 8px 14px;
  }
  .hud-epg,
  .hud-track {
    display: none;
  }
  .drawer {
    padding: 10px;
  }
  .d-head {
    min-height: 24px;
  }
  .d-tools {
    flex-wrap: nowrap;
  }
}

@media (prefers-reduced-motion: reduce) {
  .spinner {
    animation-duration: 2.4s;
  }
  .fade-enter-active,
  .fade-leave-active,
  .hud-enter-active,
  .hud-leave-active,
  .drawer-enter-active,
  .drawer-leave-active,
  .panel-enter-active,
  .panel-leave-active {
    transition: none;
  }
}
</style>
