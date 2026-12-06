<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessageBox } from 'element-plus'
import { api, humanizeApiError, getAuthToken, setAuthToken } from '@/api'
import { getTheme, setTheme, type ThemeMode } from '@/theme'
import { useAppStore } from '@/stores/app'
import { authState, logout } from '@/auth'
import { tvModeEnabled, setTvMode } from '@/composables/useSpatialNav'
import { canInstall, isStandalone, isIOS, promptInstall } from '@/pwa'
import type { Site, WebdavSource, WebdavEntry } from '@/types'
import TopBar from '@/components/TopBar.vue'
import UpgradePanel from '@/components/UpgradePanel.vue'

const app = useAppStore()
const router = useRouter()

// ===== 访问口令（服务端 -token 开启后必须一致）=====
const authTokenInput = ref(getAuthToken())
const themeMode = ref<ThemeMode>(getTheme())
const tvMode = ref(tvModeEnabled.value)
function changeTheme(m: ThemeMode) {
  themeMode.value = m
  setTheme(m)
  app.showTip('外观已切换')
}
async function installApp() {
  if (isStandalone.value) {
    app.showTip('已经在独立应用模式中运行')
    return
  }
  if (canInstall.value) {
    const accepted = await promptInstall()
    if (accepted) app.showTip('正在安装到桌面…')
    return
  }
  if (isIOS) {
    app.showTip('Safari：点底部分享按钮 → 添加到主屏幕')
    return
  }
  app.showTip('当前浏览器没有提供安装入口，可用浏览器菜单「安装应用 / 添加到主屏幕」')
}

function changeTvMode(v: boolean | string | number) {
  const on = !!v
  tvMode.value = on
  setTvMode(on)
  app.showTip(on ? '已开启大屏遥控模式：方向键移动，Enter 确认，Backspace 返回' : '已关闭大屏遥控模式')
}
async function saveAuthToken() {
  const next = authTokenInput.value.trim()
  if (next) {
    // 保存前先用「不带 Cookie」的请求验一次口令：
    // 输错后所有 API 都会 401，用户会被踢到登录页，而登录页没有口令输入框。
    try {
      const res = await fetch(`/api/status?verifyToken=${Date.now()}`, {
        credentials: 'omit',
        cache: 'no-store',
        headers: { 'X-Auth-Token': next }
      })
      if (res.status === 401) {
        app.showTip('口令不正确，未保存')
        return
      }
      if (!res.ok) {
        app.showTip(`口令校验失败（HTTP ${res.status}），未保存`)
        return
      }
    } catch {
      app.showTip('无法连接服务端校验口令，未保存')
      return
    }
  }
  setAuthToken(next)
  app.showTip(next ? '访问口令已校验并保存' : '已清除访问口令')
}

// ===== 整站备份 / 恢复 / 出厂重置 =====
const confirmReset = ref(false)

async function exportBackup(redact = false) {
  try {
    const data = await api.backup(redact)
    const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `yezhen-backup-${new Date().toISOString().slice(0, 10)}${redact ? '-redacted' : ''}.json`
    a.click()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    app.showTip(redact ? '脱敏备份已导出（不含网盘密码）' : '备份已导出')
  } catch (e) {
    app.showTip('导出失败：' + humanizeApiError(e))
  }
}

async function importBackup(e: Event) {
  const input = e.target as HTMLInputElement
  const f = input.files?.[0]
  if (!f) return
  let data: Record<string, unknown>
  try {
    data = JSON.parse(await f.text())
    if (!data || typeof data !== 'object' || Array.isArray(data)) {
      throw new Error('文件内容不是备份对象')
    }
  } catch (err) {
    app.showTip('导入失败：备份文件不是合法 JSON')
    input.value = ''
    return
  }
  // 恢复是整体覆盖：没有确认的话，选错文件就会把配置、收藏、历史全冲掉。
  try {
    await ElMessageBox.confirm(
      `将用「${f.name}」覆盖当前全部配置、收藏和播放历史。\n服务端会自动保留上一份 store.json 备份，但界面内不会自动回滚。建议先导出当前备份。`,
      '导入备份',
      {
        confirmButtonText: '覆盖并导入',
        cancelButtonText: '取消',
        type: 'warning',
        distinguishCancelAndClose: true
      }
    )
  } catch {
    input.value = ''
    return
  }
  try {
    await api.restore(data)
    app.showTip('备份已恢复，刷新页面后生效')
  } catch (err) {
    app.showTip('导入失败：' + humanizeApiError(err))
  }
  input.value = ''
}

async function resetAll() {
  if (!confirmReset.value) {
    confirmReset.value = true
    window.setTimeout(() => (confirmReset.value = false), 4000)
    return
  }
  confirmReset.value = false
  try {
    await api.reset()
    app.showTip('已恢复出厂设置，刷新页面后生效')
  } catch (e) {
    app.showTip('重置失败：' + humanizeApiError(e))
  }
}

// ===== 导航 =====
type NavKey = 'source' | 'update' | 'webdav' | 'sites' | 'data' | 'about'
const navKey = ref<NavKey>('source')
const navItems: { key: NavKey; label: string }[] = [
  { key: 'source', label: '播放源' },
  { key: 'update', label: '内容更新' },
  { key: 'webdav', label: '网盘' },
  { key: 'sites',  label: '站源' },
  { key: 'data',   label: '数据' },
  { key: 'about',  label: '关于' }
]

// ===== 播放源 =====
const subUrl      = ref('')
const subName     = ref('')
const cfgText     = ref('')
const cfgState    = ref('未配置')
const liveInput   = ref('')
const liveSources = ref<{ name: string; url: string }[]>([])
const curLiveUrl  = ref('')
const showPresets = ref(false)

// ===== 内容更新 =====
const crawlSummary = ref('')
const crawling     = ref(false)

// ===== 站源 =====
const sites        = ref<Site[]>([])
const enabledKeys  = ref<Set<string>>(new Set())
const totalSites   = ref(0)
const showSites    = ref(false)
const showAll      = ref(false)
const speedResults = ref<Record<string, { ms: number; ok: boolean }>>({})
const speedTested  = ref(false)
const testing      = ref(false)
// “站源筛选”开关必须真的影响列表，而不只是改文案
const visibleSites = computed(() => showAll.value ? sites.value : sites.value.filter((s) => s.usable))

// ===== 网盘 =====
const wdSources  = ref<WebdavSource[]>([])
const wdEditOpen = ref(false)
const wdForm     = ref<WebdavSource>({ id: '', name: '', url: '', user: '', pass: '', root: '' })
const wdMsg      = ref('')
const wdMsgOk    = ref(false)
const wdTesting  = ref(false)
// 编辑已有挂载时，服务端只回显掩码；用它提示「留空 = 沿用已保存密码」
const wdHasSavedPass = ref(false)

// 根目录选择器
const wdPickOpen    = ref(false)
const wdPickLoading = ref(false)
const wdPickMsg     = ref('')
const wdPickEntries = ref<WebdavEntry[]>([])
const wdPickStack   = ref<{ path: string; name: string }[]>([])
const wdPickDirs    = computed(() => wdPickEntries.value.filter((e) => e.isDir))

// ===== 数据 =====
const confirmClear = ref(false)
let   ccTimer = 0

// ===== 云端同步（WebDAV） =====
const SYNC_SRC_KEY = 'yz_sync_source'
const SYNC_PATH_KEY = 'yz_sync_path'
function readLocal(key: string, def: string): string {
  try { return localStorage.getItem(key) || def } catch { return def }
}
function writeLocal(key: string, v: string) {
  try { localStorage.setItem(key, v) } catch { /* ignore */ }
}
const syncSourceId = ref(readLocal(SYNC_SRC_KEY, ''))
const syncPath = ref(readLocal(SYNC_PATH_KEY, '/yezhen-sync.json'))
const syncBusy = ref<'' | 'up' | 'down'>('')
const syncMsg = ref('')
const syncOk = ref(false)
const syncAuto = ref(false)
const syncOnStart = ref(false)
const syncInterval = ref(15)
const syncLastUpload = ref(0)
const syncLastMerge = ref(0)
const syncLastError = ref('')

function applySyncConfig(c: any) {
  if (!c) return
  syncSourceId.value = c.sourceId || syncSourceId.value
  syncPath.value = c.path || '/yezhen-sync.json'
  syncAuto.value = !!c.autoUpload
  syncOnStart.value = !!c.mergeOnStart
  syncInterval.value = Number(c.intervalMin) || 15
  syncLastUpload.value = Number(c.lastUpload) || 0
  syncLastMerge.value = Number(c.lastMerge) || 0
  syncLastError.value = String(c.lastError || '')
}

async function loadSyncConfig() {
  try {
    applySyncConfig(await api.syncConfig())
  } catch { /* 设置页不因同步配置加载失败而报错 */ }
}

async function saveSyncCfg() {
  writeLocal(SYNC_SRC_KEY, syncSourceId.value)
  writeLocal(SYNC_PATH_KEY, syncPath.value.trim() || '/yezhen-sync.json')
  try {
    const c = await api.saveSyncConfig({
      sourceId: syncSourceId.value,
      path: syncPath.value.trim() || '/yezhen-sync.json',
      autoUpload: syncAuto.value,
      mergeOnStart: syncOnStart.value,
      intervalMin: syncInterval.value
    })
    syncLastError.value = String(c.lastError || '')
  } catch (e: any) {
    syncMsg.value = '保存同步配置失败：' + humanizeApiError(e)
    syncOk.value = false
  }
}

function syncTarget(): boolean {
  if (!syncSourceId.value) {
    syncMsg.value = '先选择一个 WebDAV 网盘'
    syncOk.value = false
    return false
  }
  return true
}

function changeSyncAuto(v: boolean | string | number) {
  syncAuto.value = !!v
  void saveSyncCfg()
  app.showTip(syncAuto.value ? '已开启自动上传' : '已关闭自动上传')
}
function changeSyncOnStart(v: boolean | string | number) {
  syncOnStart.value = !!v
  void saveSyncCfg()
  app.showTip(syncOnStart.value ? '下次启动时会自动合并云端数据' : '已关闭启动自动合并')
}
function changeSyncInterval(v: number) {
  syncInterval.value = v
  void saveSyncCfg()
}
function fmtSyncTime(ms: number): string {
  if (!ms) return '从未'
  try { return new Date(ms).toLocaleString() } catch { return '—' }
}

async function syncUpload() {
  if (!syncTarget()) return
  await saveSyncCfg()
  syncBusy.value = 'up'
  syncMsg.value = ''
  try {
    const r = await api.syncUpload(syncSourceId.value, syncPath.value.trim())
    syncOk.value = true
    syncMsg.value = `已上传：历史 ${r.history} 条、收藏 ${r.favorites} 部、分组 ${r.groups} 个`
    await loadSyncConfig()
  } catch (e: any) {
    syncOk.value = false
    syncMsg.value = '上传失败：' + humanizeApiError(e)
  } finally {
    syncBusy.value = ''
  }
}
async function syncDownload() {
  if (!syncTarget()) return
  try {
    await ElMessageBox.confirm(
      '从云端读取播放历史与收藏并合并到本地。同一记录会取较新的，本地已有数据不会被删除。',
      '从云端合并',
      { confirmButtonText: '开始合并', cancelButtonText: '取消' }
    )
  } catch {
    return
  }
  await saveSyncCfg()
  syncBusy.value = 'down'
  syncMsg.value = ''
  try {
    const r = await api.syncDownload(syncSourceId.value, syncPath.value.trim())
    const m = r.merged
    syncOk.value = true
    syncMsg.value = `合并完成：新增历史 ${m.historyAdded}、更新 ${m.historyUpdated}、网盘记录 ${m.wdAdded}、收藏 ${m.favoritesAdded}、分组 ${m.groupsAdded}`
    await loadSyncConfig()
  } catch (e: any) {
    syncOk.value = false
    syncMsg.value = '合并失败：' + humanizeApiError(e)
  } finally {
    syncBusy.value = ''
  }
}

// 设置页打开时定期刷新云端同步状态（自动上传由服务端执行）
let syncStatusTimer = 0
onMounted(() => {
  syncStatusTimer = window.setInterval(() => { void loadSyncConfig() }, 30000)
})
onUnmounted(() => {
  if (syncStatusTimer) window.clearInterval(syncStatusTimer)
})

// ===== 关于 =====
const showPrivacy = ref(false)
const appVersion  = ref('加载中...')
const buildTime   = ref('')
const osArch      = ref('')

function goMetrics() {
  router.push('/metrics')
}

// ==============================
onMounted(load)

async function load() {
  const [st, list, wdList, liveList, syncCfg] = await Promise.all([
    api.status(), api.sites(), api.webdavSources(), api.liveSources(), api.syncConfig().catch(() => null)
  ])
  subName.value      = st.subName || ''
  totalSites.value   = st.totalSites
  crawlSummary.value = st.crawlSummary || ''
  // configUrl 既是点播配置地址，也是订阅地址（订阅时一起保存了）
  // 有 subName 说明是通过订阅导入的，把地址回填到 subUrl 方便用户查看/修改
  if (st.configUrl) {
    cfgText.value  = st.configUrl
    cfgState.value = '已配置'
    if (st.subName) subUrl.value = st.configUrl  // 订阅地址回填
  } else {
    cfgState.value = list.length > 0 ? '已导入' : '未配置'
  }
  curLiveUrl.value = st.liveUrl || ''
  liveInput.value  = st.liveUrl || ''
  sites.value      = list
  enabledKeys.value = new Set(list.filter((s: Site) => s.enabled).map((s: Site) => s.key))
  wdSources.value   = wdList
  liveSources.value = liveList
  if (syncCfg) applySyncConfig(syncCfg)
  if (!wdList.some((x) => x.id === syncSourceId.value)) {
    syncSourceId.value = wdList[0]?.id || ''
  }

  // 加载版本信息 + 各网盘上次识别到的数量（用于「识别影视」入口摘要）
  loadVersionInfo()
  // 不 await：摘要晚点出来无所谓，别拖慢设置页首屏
  void loadWdScanCache()
}

async function loadVersionInfo() {
  try {
    const res = await fetch('/api/version')
    const data = await res.json()
    appVersion.value = data.appVersion || 'v1.0.0'
    buildTime.value = data.buildTime || ''
    osArch.value = `${data.osType}/${data.arch}`
  } catch (err) {
    console.error('获取版本信息失败:', err)
    appVersion.value = 'v1.0.0'
  }
}

// ---------- 播放源 ----------
async function doSubscribe() {
  const v = subUrl.value.trim()
  if (!v) { app.showTip('先填订阅链接'); return }
  try {
    const r = await api.subscribe(v)
    app.showTip(`订阅成功：${r.name || '订阅源'} · ${r.sites} 站点 · ${r.lives} 个直播源`)
    subName.value = r.name || ''
    // 不清空 subUrl，保留地址让用户可查看和再次修改
    await load()
    app.notifyFeedRefresh() // 通知首页重载 Feed
  } catch (e: any) { app.showTip('订阅失败：' + humanizeApiError(e)) }
}

async function doImportCfg() {
  const v = cfgText.value.trim()
  if (!v) { app.showTip('先填配置地址或 JSON'); return }
  try {
    const r = await api.loadConfig(v)
    app.showTip(`导入成功：${r.count} 个站源`)
    cfgState.value = '已导入'
    await load()
  } catch (e: any) { app.showTip('导入失败：' + humanizeApiError(e)) }
}

async function doSetLive() {
  const v = liveInput.value.trim()
  if (!v) { app.showTip('先填直播源地址'); return }
  await api.setLiveUrl(v)
  curLiveUrl.value = v
  app.showTip('直播源已保存')
}

async function selectLive(url: string) {
  await api.setLiveUrl(url)
  curLiveUrl.value = url
  liveInput.value  = url
  app.showTip('已切换直播源')
}

// ---------- 内容更新 ----------
async function doCrawl() {
  crawling.value = true
  await api.triggerCrawl()
  app.showTip('已开始更新…')
  setTimeout(async () => {
    const st = await api.status()
    crawlSummary.value = st.crawlSummary || ''
    crawling.value = false
  }, 3000)
}

// ---------- 站源 ----------
async function toggleSite(s: Site, val: boolean | string | number) {
  const on = val as boolean
  const next = new Set(enabledKeys.value)
  if (on) next.add(s.key); else next.delete(s.key)
  enabledKeys.value = next
  await api.setEnabled([...next])}

function setAllEnabled() {
  const keys = sites.value.filter((s: Site) => s.usable).map((s: Site) => s.key)
  enabledKeys.value = new Set(keys)
  api.setEnabled(keys)
  app.showTip('已启用全部可用站源')
}

async function speedTest() {
  testing.value = true
  speedResults.value = {}
  app.showTip('开始测速，约 40 秒…')
  try {
    const list = await api.sitesSpeed()
    for (const r of list) speedResults.value[r.key] = { ms: r.ms, ok: r.ok }
    speedTested.value = true
    const ok = list.filter((r: any) => r.ok).length
    app.showTip(`测速完成：${ok}/${list.length} 个可用，已按速度排序`)
    sites.value = [...sites.value].sort((a: Site, b: Site) => {
      const sa = speedResults.value[a.key]
      const sb = speedResults.value[b.key]
      if (!sa && !sb) return 0
      if (!sa) return 1; if (!sb) return -1
      if (sa.ok !== sb.ok) return sa.ok ? -1 : 1
      return sa.ms - sb.ms
    })
  } catch (e: any) {
    app.showTip('测速失败：' + humanizeApiError(e))
  } finally { testing.value = false }
}

function enableFastest5() {
  const okList = Object.entries(speedResults.value)
    .filter(([, v]) => v.ok).sort((a, b) => a[1].ms - b[1].ms).slice(0, 5).map(([k]) => k)
  if (!okList.length) { app.showTip('先测速再启用'); return }
  enabledKeys.value = new Set(okList)
  api.setEnabled(okList)
  app.showTip('已启用最快 ' + okList.length + ' 个站源')
}

function enabledCount() {
  return sites.value.filter((s: Site) => s.usable && enabledKeys.value.has(s.key)).length
}

function speedText(key: string) {
  const r = speedResults.value[key]
  if (!r) return ''
  return r.ok ? r.ms + ' ms' : '不通'
}

function speedOk(key: string): boolean | null {
  const r = speedResults.value[key]
  return r ? r.ok : null
}

// ---------- 识别影视 ----------
// 与鸿蒙版一致：递归扫描目录树，把视频文件按命名规范聚合成「电影 / 剧集」。
// 结果由后端缓存（store.SaveWebdavScan），网盘页进入源时优先读缓存。
const wdScanOpen = ref(false)
const wdScanSrcId = ref('')
const wdScanDepth = ref(6)
const wdScanning = ref(false)
const wdScanMsg = ref('')
const wdScanMsgOk = ref(false)
const wdScanCount = ref(0)
// 每个源上次识别到的数量，用于在入口上显示摘要
const wdScanCache = ref<Record<string, number>>({})

const wdScanSummary = computed(() => {
  const total = Object.values(wdScanCache.value).reduce((a, b) => a + b, 0)
  if (total > 0) {
    const n = Object.keys(wdScanCache.value).length
    return `已识别 ${total} 部${n > 1 ? ` · ${n} 个网盘` : ''}`
  }
  return '扫描网盘目录，自动聚合成电影 / 剧集'
})

const wdScanSrc = computed(() => wdSources.value.find((s) => s.id === wdScanSrcId.value))

async function loadWdScanCache() {
  // 逐个源读缓存；没扫过的接口会返回空数组
  const out: Record<string, number> = {}
  await Promise.all(
    wdSources.value.map(async (s) => {
      try {
        const list = await api.webdavVods(s.id)
        if (list.length > 0) out[s.id] = list.length
      } catch {
        /* 单个源失败不影响其他 */
      }
    })
  )
  wdScanCache.value = out
}

function openWdScan() {
  if (!wdSources.value.length) return
  wdScanSrcId.value = wdSources.value[0].id
  wdScanMsg.value = ''
  wdScanMsgOk.value = false
  wdScanCount.value = wdScanCache.value[wdScanSrcId.value] || 0
  wdScanOpen.value = true
}

async function doWdScan() {
  const src = wdScanSrc.value
  if (!src) {
    wdScanMsg.value = '请选择要扫描的网盘'
    wdScanMsgOk.value = false
    return
  }
  wdScanning.value = true
  wdScanMsg.value = '正在扫描目录…大网盘可能要十几秒'
  wdScanMsgOk.value = false
  try {
    const list = await api.webdavScan(src, wdScanDepth.value)
    wdScanCount.value = list.length
    wdScanCache.value = { ...wdScanCache.value, [src.id]: list.length }
    if (list.length === 0) {
      wdScanMsg.value = '没识别到影视。可能是目录层级超过扫描深度，或文件名不含集数标记'
    } else {
      const series = list.filter((v) => v.kind === 'series').length
      wdScanMsg.value = `识别到 ${list.length} 部（电影 ${list.length - series} · 剧集 ${series}）`
      wdScanMsgOk.value = true
    }
  } catch (e: any) {
    wdScanMsg.value = humanizeApiError(e)
    wdScanMsgOk.value = false
  }
  wdScanning.value = false
}

// 扫完跳去网盘页看结果（网盘页会优先读缓存，不会重复扫）
function gotoWdScan() {
  const src = wdScanSrc.value
  wdScanOpen.value = false
  router.push({ path: '/webdav', query: src ? { src: src.id } : {} })
}

// ---------- 账号 ----------
async function doLogout() {
  await logout()
  router.replace({ name: 'login' })
}

async function revokePrivacy() {
  try {
    await ElMessageBox.confirm(
      '撤回后需要重新阅读并同意隐私政策才能继续使用。已保存的配置、收藏和历史不会被删除。',
      '撤回隐私同意',
      { confirmButtonText: '撤回', cancelButtonText: '取消', type: 'warning' }
    )
  } catch {
    return
  }
  try {
    await api.setPrivacy(undefined, undefined, true)
    try { localStorage.removeItem('yz_privacy_agreed') } catch { /* ignore */ }
    window.location.reload()
  } catch (e) {
    app.showTip('撤回失败：' + humanizeApiError(e))
  }
}

// ---------- 网盘 ----------
function openWdAdd() {
  wdForm.value = { id: '', name: '', url: '', user: '', pass: '', root: '' }
  wdHasSavedPass.value = false
  wdMsg.value = ''
  wdEditOpen.value = true
}

function openWdEdit(s: WebdavSource) {
  // 列表接口不回显真实密码（拿到的是 ******）。不能把掩码填进密码框：
  // 一是看起来像「密码自己变成了星号」，二是原样提交/测试连接会用 ****** 去认证，必然 401。
  // 这里留空，并把「已有密码」告诉用户；留空提交时由服务端沿用已存密码。
  wdForm.value = { ...s, pass: '' }
  wdHasSavedPass.value = !!s.pass
  wdMsg.value = ''
  wdEditOpen.value = true
}

// ---------- 根目录选择器 ----------
// 列目录时用 root='' 的临时源，从服务器地址本身开始浏览，
// 这样用户能把根目录改到当前 Root 的上级，而不是只能往下选。
function wdPickSource(): WebdavSource {
  return { ...wdForm.value, root: '' }
}

function wdPickLabel(): string {
  const names = wdPickStack.value.map((x) => x.name)
  return ['根目录', ...names].join(' / ')
}

function decodePathOnce(p: string): string {
  try { return decodeURIComponent(p) } catch { return p }
}

function wdRootFromHref(href: string): string {
  if (!href) return ''
  try {
    const base = new URL(wdForm.value.url).pathname.replace(/\/+$/, '')
    const full = new URL(href, wdForm.value.url).pathname.replace(/\/+$/, '')
    const rel = full.startsWith(base) ? full.slice(base.length) : full
    return decodePathOnce(rel || '/')
  } catch {
    return decodePathOnce(href)
  }
}

async function loadWdPick(path: string) {
  wdPickLoading.value = true
  wdPickMsg.value = ''
  try {
    wdPickEntries.value = await api.webdavList(wdPickSource(), path)
  } catch (e: any) {
    wdPickEntries.value = []
    wdPickMsg.value = humanizeApiError(e)
  } finally {
    wdPickLoading.value = false
  }
}

async function openWdPicker() {
  if (!wdForm.value.url.trim()) {
    wdMsg.value = '先填服务器地址，再选择目录'
    wdMsgOk.value = false
    return
  }
  wdPickStack.value = []
  wdPickEntries.value = []
  wdPickMsg.value = ''
  wdPickOpen.value = true
  await loadWdPick('')
}

async function enterWdPick(e: WebdavEntry) {
  if (!e.isDir) return
  wdPickStack.value.push({ path: e.href, name: e.name })
  await loadWdPick(e.href)
}

async function wdPickUp() {
  if (!wdPickStack.value.length) return
  wdPickStack.value.pop()
  const parent = wdPickStack.value[wdPickStack.value.length - 1]
  await loadWdPick(parent?.path || '')
}

function chooseWdRoot() {
  const cur = wdPickStack.value[wdPickStack.value.length - 1]
  wdForm.value.root = cur ? wdRootFromHref(cur.path) : ''
  wdPickOpen.value = false
  wdMsg.value = wdForm.value.root ? `已选择根目录：${wdForm.value.root}` : '已选择服务器根目录'
  wdMsgOk.value = true
}

async function testWd() {
  if (!wdForm.value.url.trim()) { wdMsg.value = '先填服务器地址'; wdMsgOk.value = false; return }
  wdTesting.value = true
  try {
    const r = await api.webdavProbe(wdForm.value)
    wdMsg.value  = `连接成功，根目录有 ${r.count} 项`; wdMsgOk.value = true
  } catch (e: any) { wdMsg.value = humanizeApiError(e); wdMsgOk.value = false }
  wdTesting.value = false
}

async function saveWd() {
  const url = wdForm.value.url.trim()
  if (!url) { wdMsg.value = '请填服务器地址'; wdMsgOk.value = false; return }
  if (!/^https?:\/\//.test(url)) { wdMsg.value = '地址要以 http:// 或 https:// 开头'; wdMsgOk.value = false; return }
  const f = { ...wdForm.value, url }
  if (!f.name) { try { f.name = new URL(url).host } catch { f.name = url } }
  await api.saveWebdavSource(f)
  wdSources.value = await api.webdavSources()
  await loadWdScanCache()
  wdEditOpen.value = false
  app.showTip('已保存「' + f.name + '」')
}

async function removeWd(s: WebdavSource) {
  await api.removeWebdavSource(s.id)
  wdSources.value = await api.webdavSources()
  await loadWdScanCache()
  wdEditOpen.value = false
  app.showTip('已删除「' + s.name + '」')
}

// ---------- 数据 ----------
async function clearHistory() {
  if (!confirmClear.value) {
    confirmClear.value = true
    app.showTip('再点一次确认清除播放记录')
    if (ccTimer) clearTimeout(ccTimer)
    ccTimer = window.setTimeout(() => confirmClear.value = false, 6000)
    return
  }
  confirmClear.value = false
  if (ccTimer) clearTimeout(ccTimer)
  await api.clearHistory()
  app.showTip('已清除播放记录')
}
</script>

<template>
  <div class="page">
    <TopBar />
    <div class="settings-layout">

      <!-- 左侧导航 -->
      <nav class="settings-nav">
        <div
          v-for="n in navItems"
          :key="n.key"
          class="nav-item"
          :class="{ active: navKey === n.key }"
          @click="navKey = n.key"
        >
          <span class="nav-bar"></span>
          <span class="nav-label">{{ n.label }}</span>
          <span v-if="n.key === 'sites' && totalSites > 0" class="nav-badge">
            {{ enabledCount() }}/{{ totalSites }}
          </span>
        </div>
      </nav>

      <!-- 细分割线 -->
      <div class="nav-divider"></div>

      <!-- 右侧内容区 -->
      <div class="settings-content">

        <!-- ========== 播放源 ========== -->
        <template v-if="navKey === 'source'">
          <div class="section-label">播放源</div>
          <div class="card">
            <!-- 订阅 -->
            <div class="srow srow-sub">
              <div class="srow-sub-head">
                <span class="srow-title">订阅</span>
                <span v-if="subName" class="srow-val sub-name">{{ subName }}</span>
                <span v-else class="srow-dim">未订阅</span>
              </div>
              <div class="srow-sub-body">
                <el-input
                  v-model="subUrl"
                  placeholder="订阅链接（https://…/subscribe.json）"
                  clearable
                  size="small"
                  style="flex:1"
                />
                <el-button type="primary" size="small" @click="doSubscribe">
                  {{ subName ? '重新订阅' : '订阅' }}
                </el-button>
              </div>
            </div>
            <div class="sdiv"></div>
            <!-- 点播配置 -->
            <div class="srow">
              <div class="srow-left">
                <span class="srow-title">点播配置</span>
                <span :class="cfgState === '未配置' ? 'srow-dim' : 'srow-val'">{{ cfgState }}</span>
              </div>
              <div class="srow-right">
                <el-input v-model="cfgText" placeholder="配置地址 / 整段 JSON" clearable size="small" />
                <el-button size="small" @click="doImportCfg">导入</el-button>
              </div>
            </div>
            <div class="sdiv"></div>
            <!-- 直播源 -->
            <div class="srow">
              <div class="srow-left">
                <span class="srow-title">直播源</span>
                <span v-if="curLiveUrl" class="srow-dim srow-url">{{ curLiveUrl }}</span>
                <span v-else class="srow-dim">未设置</span>
              </div>
              <div class="srow-right">
                <el-input v-model="liveInput" placeholder="m3u / txt 直播源地址" clearable size="small" />
                <el-button size="small" @click="doSetLive">保存</el-button>
              </div>
            </div>
            <!-- 订阅直播源列表折叠 -->
            <template v-if="liveSources.length">
              <div class="sdiv"></div>
              <div class="srow srow-clickable" @click="showPresets = !showPresets">
                <div class="srow-left">
                  <span class="srow-title">订阅直播源</span>
                  <span class="srow-dim">{{ liveSources.length }} 个 · {{ showPresets ? '收起' : '展开' }}</span>
                </div>
                <span class="arrow">›</span>
              </div>
              <template v-if="showPresets">
                <div v-for="(p, i) in liveSources" :key="i" class="schild" :class="{ 'schild-hot': curLiveUrl === p.url }" @click="selectLive(p.url)">
                  <span class="schild-name">{{ p.name }}</span>
                  <span class="schild-val">{{ curLiveUrl === p.url ? '✓ 使用中' : '使用' }}</span>
                </div>
              </template>
            </template>
          </div>
        </template>

        <!-- ========== 内容更新 ========== -->
        <template v-else-if="navKey === 'update'">
          <div class="section-label">内容更新</div>
          <div class="card">
            <div class="srow">
              <div class="srow-left">
                <span class="srow-title">上次更新</span>
                <span class="srow-dim">{{ crawlSummary || '暂无更新记录，可以点「立即更新」' }}</span>
              </div>
            </div>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" @click="doCrawl">
              <span class="srow-title">{{ crawling ? '正在抓取最新影片…' : '立即更新' }}</span>
              <span class="arrow">›</span>
            </div>
          </div>
          <div class="note">每 6 小时自动刷新远程配置并抓取各站最新影片。</div>
        </template>

        <!-- ========== 网盘 ========== -->
        <template v-else-if="navKey === 'webdav'">
          <div class="section-label">网盘</div>
          <div class="card">
            <div class="srow srow-clickable" @click="openWdAdd">
              <div class="srow-left">
                <span class="srow-title">添加挂载</span>
                <span class="srow-dim">{{ wdSources.length }} 个已挂载</span>
              </div>
              <span class="arrow">›</span>
            </div>
            <!-- 识别影视：与鸿蒙版一致，扫目录树把视频文件聚合成电影/剧集 -->
            <div class="sdiv"></div>
            <div v-if="wdSources.length" class="srow srow-clickable" @click="openWdScan">
              <div class="srow-left">
                <span class="srow-title">识别影视</span>
                <span class="srow-dim">{{ wdScanSummary }}</span>
              </div>
              <span class="arrow">›</span>
            </div>
            <div v-else class="srow srow-disabled">
              <div class="srow-left">
                <span class="srow-title">识别影视</span>
                <span class="srow-dim">先添加一个网盘挂载</span>
              </div>
            </div>
            <template v-if="!wdSources.length">
              <div class="sdiv"></div>
              <p class="note" style="padding:12px 18px 16px">挂载 WebDAV 网盘（Alist / 群晖 / Nextcloud 等）后，可在网盘页浏览目录、识别并播放影视资源。</p>
            </template>
            <template v-else>
              <div v-for="(s, i) in wdSources" :key="s.id">
                <div class="sdiv"></div>
                <div class="srow srow-clickable" @click="openWdEdit(s)">
                  <div class="srow-left">
                    <span class="srow-title">{{ s.name }}</span>
                    <span class="srow-dim srow-url">{{ s.url }}</span>
                  </div>
                  <span class="arrow">›</span>
                </div>
              </div>
            </template>
          </div>
        </template>

        <!-- ========== 站源 ========== -->
        <template v-else-if="navKey === 'sites'">
          <div class="section-label">站源</div>
          <div class="card">
            <div class="srow srow-clickable" @click="showSites = !showSites">
              <div class="srow-left">
                <span class="srow-title">站源列表</span>
                <span class="srow-dim">{{ sites.length }} 个 · 已启用 {{ enabledCount() }} · {{ showSites ? '收起' : '展开' }}</span>
              </div>
              <span class="arrow">›</span>
            </div>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" @click="speedTest">
              <span class="srow-title">{{ testing ? '正在测速…' : '测速排行' }}</span>
              <span class="arrow">›</span>
            </div>
            <template v-if="speedTested">
              <div class="sdiv"></div>
              <div class="srow srow-clickable" @click="enableFastest5">
                <span class="srow-title">启用最快的 5 个</span>
                <span class="arrow">›</span>
              </div>
              <div class="sdiv"></div>
              <div class="srow srow-clickable" @click="setAllEnabled">
                <span class="srow-title">全部启用</span>
                <span class="arrow">›</span>
              </div>
            </template>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" @click="showAll = !showAll; load()">
              <div class="srow-left">
                <span class="srow-title">站源筛选</span>
                <span class="srow-dim">{{ showAll ? '全部' : '仅可用' }}</span>
              </div>
              <span class="arrow">›</span>
            </div>
            <!-- 站源详细列表 -->
            <template v-if="showSites">
              <div class="sdiv"></div>
              <p v-if="!sites.length" class="note" style="padding:12px 18px 16px">暂无站点配置，可以去「播放源 → 点播配置」导入。</p>
              <p v-else-if="!visibleSites.length" class="note" style="padding:12px 18px 16px">当前没有可用站源，可以切换到「全部」查看失败原因，或回到「播放源」重新订阅 / 测速。</p>
              <div v-for="s in visibleSites" :key="s.key" class="site-row">
                <div class="site-bar">
                  <el-switch :model-value="enabledKeys.has(s.key)" :disabled="!s.usable" @change="(v: any) => toggleSite(s, v)" />
                </div>
                <div class="site-info">
                  <div class="site-name">
                    {{ s.name }}
                    <span v-if="speedResults[s.key]" class="speed-tag" :class="{ ok: speedOk(s.key) === true, fail: speedOk(s.key) === false }">
                      {{ speedText(s.key) }}
                    </span>
                  </div>
                  <div class="site-meta" :class="{ warn: !s.usable }">{{ s.usable ? s.api : s.reason }}</div>
                </div>
                <span v-if="!s.usable" class="unusable-tag">不可用</span>
              </div>
            </template>
          </div>
        </template>

        <!-- ========== 数据 ========== -->
        <template v-else-if="navKey === 'data'">
          <div class="section-label">数据</div>
          <div class="card">
            <div class="srow">
              <span class="srow-title">访问口令</span>
              <span class="srow-val">服务端设置 -token 时填写</span>
            </div>
            <div class="srow">
              <el-input
                v-model="authTokenInput"
                size="small"
                type="password"
                show-password
                placeholder="留空表示未启用口令"
                class="token-input"
              />
              <el-button size="small" type="primary" @click="saveAuthToken">保存</el-button>
            </div>
            <div class="sdiv"></div>
            <div class="srow">
              <span class="srow-title">外观</span>
              <span class="theme-chips">
                <span
                  v-for="t in ([{ k: 'dark', n: '深色' }, { k: 'light', n: '浅色' }, { k: 'system', n: '跟随系统' }] as const)"
                  :key="t.k"
                  class="chip"
                  :class="{ active: themeMode === t.k }"
                  @click="changeTheme(t.k)"
                >{{ t.n }}</span>
              </span>
            </div>
            <div class="sdiv"></div>
            <div class="srow">
              <div class="srow-left">
                <span class="srow-title">大屏遥控模式</span>
                <span class="srow-dim">方向键移动焦点 · Enter 确认 · Backspace 返回</span>
              </div>
              <el-switch :model-value="tvMode" @change="changeTvMode" />
            </div>
            <template v-if="!isStandalone">
              <div class="sdiv"></div>
              <div class="srow srow-clickable" @click="installApp">
                <span class="srow-title">安装到桌面</span>
                <span class="srow-val">{{ canInstall ? '可安装为独立应用' : (isIOS ? 'Safari 添加到主屏幕' : '使用浏览器菜单安装') }}</span>
                <span class="arrow">›</span>
              </div>
            </template>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" @click="exportBackup()">
              <span class="srow-title">导出备份</span>
              <span class="srow-val">含网盘密码，仅自己保存</span>
              <span class="arrow">›</span>
            </div>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" @click="exportBackup(true)">
              <span class="srow-title">导出脱敏备份</span>
              <span class="srow-val">不含网盘密码，可分享 / 排查问题</span>
              <span class="arrow">›</span>
            </div>
            <div class="sdiv"></div>
            <label class="srow srow-clickable" style="cursor:pointer">
              <span class="srow-title">导入备份</span>
              <span class="srow-val">整体替换当前数据</span>
              <span class="arrow">›</span>
              <input type="file" accept="application/json,.json" style="display:none" @change="importBackup" />
            </label>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" :class="{ warn: confirmReset }" @click="resetAll">
              <span class="srow-title" :class="{ warn: confirmReset }">
                {{ confirmReset ? '再次点击确认恢复出厂' : '恢复出厂设置' }}
              </span>
              <span class="arrow">›</span>
            </div>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" :class="{ warn: confirmClear }" @click="clearHistory">
              <span class="srow-title" :class="{ warn: confirmClear }">
                {{ confirmClear ? '再次点击确认清除播放记录' : '清除播放记录' }}
              </span>
              <span class="arrow">›</span>
            </div>
          </div>

          <div class="section-label">云端同步</div>
          <div class="card">
            <div class="srow">
              <div class="srow-left">
                <span class="srow-title">同步播放历史 / 收藏</span>
                <span class="srow-dim">写入你自己的 WebDAV，供多台设备合并使用</span>
              </div>
            </div>
            <template v-if="wdSources.length">
              <div class="sdiv"></div>
              <div class="sync-row">
                <el-select v-model="syncSourceId" placeholder="选择 WebDAV 网盘" @change="saveSyncCfg">
                  <el-option v-for="s in wdSources" :key="s.id" :label="s.name" :value="s.id" />
                </el-select>
                <el-input
                  v-model="syncPath"
                  placeholder="/yezhen-sync.json"
                  clearable
                  @change="saveSyncCfg"
                />
              </div>
              <div class="sdiv"></div>
              <div class="sync-actions">
                <el-button :loading="syncBusy === 'up'" :disabled="!!syncBusy" @click="syncUpload">
                  上传到云端
                </el-button>
                <el-button :loading="syncBusy === 'down'" :disabled="!!syncBusy" @click="syncDownload">
                  从云端合并
                </el-button>
              </div>
              <p v-if="syncMsg" class="wd-msg" :class="{ ok: syncOk }">{{ syncMsg }}</p>
              <div class="sdiv"></div>
              <div class="srow">
                <div class="srow-left">
                  <span class="srow-title">自动上传</span>
                  <span class="srow-dim">先合并云端，再把本地变更传回去</span>
                </div>
                <el-switch :model-value="syncAuto" @change="changeSyncAuto" />
              </div>
              <div class="sdiv"></div>
              <div class="srow">
                <div class="srow-left">
                  <span class="srow-title">启动时自动合并</span>
                  <span class="srow-dim">服务启动后从云端拉取一次</span>
                </div>
                <el-switch :model-value="syncOnStart" @change="changeSyncOnStart" />
              </div>
              <div class="sdiv"></div>
              <div class="srow">
                <span class="srow-title">自动上传间隔</span>
                <el-select :model-value="syncInterval" style="width: 140px" @change="changeSyncInterval">
                  <el-option :value="5" label="5 分钟" />
                  <el-option :value="15" label="15 分钟" />
                  <el-option :value="30" label="30 分钟" />
                  <el-option :value="60" label="1 小时" />
                  <el-option :value="120" label="2 小时" />
                </el-select>
              </div>
              <div class="sdiv"></div>
              <div class="srow">
                <span class="srow-title">最近同步</span>
                <span class="srow-dim">上传 {{ fmtSyncTime(syncLastUpload) }} · 合并 {{ fmtSyncTime(syncLastMerge) }}</span>
              </div>
              <p v-if="syncLastError" class="wd-msg" style="padding:0 18px 12px">{{ syncLastError }}</p>
              <p class="note" style="padding:10px 18px 14px">
                手动上传会覆盖云端文件；自动上传会先合并云端，再上传合并结果。普通合并只增不删，同一条历史取较新记录。
              </p>
            </template>
            <template v-else>
              <div class="sdiv"></div>
              <p class="note" style="padding:12px 18px 16px">
                先添加一个 WebDAV 网盘，才能把历史/收藏同步到云端。
                <el-button size="small" style="margin-left:8px" @click="navKey = 'webdav'">去添加</el-button>
              </p>
            </template>
          </div>
        </template>

        <!-- ========== 关于 ========== -->
        <template v-else-if="navKey === 'about'">
          <div class="section-label">关于</div>
          <div class="card">
            <div class="srow">
              <span class="srow-title">版本</span>
              <span class="srow-val">{{ appVersion }}</span>
            </div>
            <div class="sdiv" v-if="buildTime"></div>
            <div class="srow" v-if="buildTime">
              <span class="srow-title">构建时间</span>
              <span class="srow-dim">{{ buildTime }}</span>
            </div>
            <div class="sdiv" v-if="osArch"></div>
            <div class="srow" v-if="osArch">
              <span class="srow-title">平台架构</span>
              <span class="srow-dim">{{ osArch }}</span>
            </div>
            <template v-if="authState.needLogin">
              <div class="sdiv"></div>
              <div class="srow">
                <span class="srow-title">当前账号</span>
                <span class="srow-val">{{ authState.user || '已登录' }}</span>
              </div>
              <div class="sdiv"></div>
              <div class="srow srow-clickable" @click="doLogout">
                <span class="srow-title">退出登录</span>
                <span class="srow-val warn-text">退出</span>
              </div>
            </template>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" @click="showPrivacy = !showPrivacy">
              <span class="srow-title">隐私政策</span>
              <span class="srow-val">{{ showPrivacy ? '收起' : '查看' }}</span>
              <span class="arrow" style="margin-left:8px">›</span>
            </div>
            <template v-if="showPrivacy">
              <div class="sdiv"></div>
              <div class="privacy-block">
                <p>本应用不包含广告、统计 SDK 或第三方追踪。</p>
                <p>· 源地址、收藏、历史、播放进度保存在你自行部署的服务端 data 目录，不会上传到开发者服务器。</p>
                <p>· 网络请求只发往你填写的第三方站源 / 网盘地址。</p>
                <p>· 是否启用账号登录由部署者通过 -user / -pass 决定；启用后账号仅用于本机鉴权。</p>
                <p>· 本应用为播放器前端，不提供、不存储、不分发任何影视内容；内容全部来自你自行填写的第三方接口。</p>
              </div>
              <div class="sdiv"></div>
              <div class="srow srow-clickable" @click="revokePrivacy">
                <span class="srow-title">撤回隐私同意</span>
                <span class="srow-val warn-text">重新确认</span>
                <span class="arrow" style="margin-left:8px">›</span>
              </div>
            </template>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" @click="router.push('/direct')">
              <span class="srow-title">直连播放</span>
              <span class="srow-val">粘贴 m3u8 / mp4 地址</span>
              <span class="arrow" style="margin-left:8px">›</span>
            </div>
            <div class="sdiv"></div>
            <div class="srow srow-clickable" @click="goMetrics">
              <span class="srow-title">性能监控</span>
              <span class="srow-val">查看运行指标</span>
              <span class="arrow" style="margin-left:8px">›</span>
            </div>
            <div class="sdiv"></div>
            <div class="srow">
              <span class="srow-title">技术栈</span>
              <span class="srow-dim">Vue3 + Vite4 + TypeScript + Element Plus + Go</span>
            </div>
          </div>

          <!-- 升级检测 -->
          <div class="section-label" style="margin-top: 20px">系统更新</div>
          <UpgradePanel :can-restart="!!app.status?.canRestart" />
        </template>

      </div>
    </div>
  </div>

  <!-- ========== 识别影视弹窗 ========== -->
  <el-dialog v-model="wdScanOpen" title="识别影视" width="min(520px, 92vw)" append-to-body>
    <div class="wd-form">
      <p class="scan-tip">递归扫描所选网盘的目录树，把视频文件按命名规范聚合成「电影 / 剧集」，识别完成后可在网盘页选集播放。</p>

      <div class="scan-field">
        <span class="scan-label">网盘</span>
        <el-select v-model="wdScanSrcId" style="width: 100%" @change="wdScanCount = wdScanCache[wdScanSrcId] || 0">
          <el-option v-for="s in wdSources" :key="s.id" :label="s.name" :value="s.id" />
        </el-select>
      </div>

      <div class="scan-field">
        <span class="scan-label">扫描深度</span>
        <el-select v-model="wdScanDepth" style="width: 100%">
          <el-option :value="3" label="3 层 · 快（目录结构简单时够用）" />
          <el-option :value="5" label="5 层 · 推荐" />
          <el-option :value="6" label="6 层 · 默认" />
          <el-option :value="8" label="8 层 · 最深（大网盘较慢）" />
        </el-select>
      </div>

      <p v-if="wdScanCount > 0 && !wdScanMsg" class="scan-cached">
        上次识别到 {{ wdScanCount }} 部，可直接去网盘页查看，或重新扫描。
      </p>
      <p v-if="wdScanMsg" class="wd-msg" :class="{ ok: wdScanMsgOk }">{{ wdScanMsg }}</p>
    </div>
    <template #footer>
      <div class="wd-footer">
        <el-button :disabled="wdScanning || wdScanCount === 0" @click="gotoWdScan">查看结果</el-button>
        <div>
          <el-button :disabled="wdScanning" @click="wdScanOpen = false">关闭</el-button>
          <el-button type="primary" :loading="wdScanning" @click="doWdScan">
            {{ wdScanning ? '正在识别…' : (wdScanCount > 0 ? '重新识别' : '开始识别') }}
          </el-button>
        </div>
      </div>
    </template>
  </el-dialog>

  <!-- ========== 网盘编辑弹窗 ========== -->
  <el-dialog
    v-model="wdEditOpen"
    :title="wdForm.id ? '编辑挂载' : '添加挂载'"
    width="min(560px, 92vw)"
    append-to-body
  >
    <div class="wd-form">
      <el-input v-model="wdForm.name" placeholder="名称（可留空，默认取域名）" clearable class="wd-input" />
      <el-input v-model="wdForm.url" placeholder="服务器地址，如 https://dav.example.com/dav" clearable class="wd-input" />
      <el-input v-model="wdForm.user" placeholder="用户名（匿名可留空）" clearable class="wd-input" />
      <el-input
        v-model="wdForm.pass"
        :placeholder="wdHasSavedPass ? '密码（留空 = 沿用已保存的密码）' : '密码'"
        type="password"
        show-password
        clearable
        class="wd-input"
      />
      <p v-if="wdHasSavedPass" class="wd-hint">密码已保存在服务端，留空即不修改；要清空请删掉挂载后重新添加。</p>
      <div class="wd-root-row">
        <el-input v-model="wdForm.root" placeholder="挂载根路径，如 /影视（可留空 = 根目录）" clearable class="wd-input" />
        <el-button size="small" :disabled="!wdForm.url.trim()" @click="openWdPicker">选择目录</el-button>
      </div>
      <p v-if="wdMsg" class="wd-msg" :class="{ ok: wdMsgOk }">{{ wdMsg }}</p>
    </div>
    <template #footer>
      <div class="wd-footer">
        <div>
          <el-button v-if="wdForm.id" type="danger" @click="removeWd(wdForm as WebdavSource)">删除</el-button>
          <el-button :loading="wdTesting" @click="testWd">测试连接</el-button>
        </div>
        <div>
          <el-button @click="wdEditOpen = false">取消</el-button>
          <el-button type="primary" @click="saveWd">保存</el-button>
        </div>
      </div>
    </template>
  </el-dialog>

  <!-- 网盘根目录选择器 -->
  <el-dialog
    v-model="wdPickOpen"
    title="选择根目录"
    width="min(560px, 92vw)"
    append-to-body
  >
    <div class="wd-pick">
      <div class="wd-pick-crumb">{{ wdPickLabel() }}</div>
      <div v-if="wdPickLoading" class="wd-pick-empty">正在读取目录…</div>
      <div v-else-if="wdPickMsg" class="wd-msg">{{ wdPickMsg }}</div>
      <div v-else-if="!wdPickDirs.length" class="wd-pick-empty">这个目录下没有子目录</div>
      <div v-else class="wd-pick-list">
        <button
          v-for="e in wdPickDirs"
          :key="e.href"
          class="wd-pick-row"
          @click="enterWdPick(e)"
        >
          <span class="wd-pick-icon" aria-hidden="true">📁</span>
          <span class="wd-pick-name">{{ e.name }}</span>
          <span class="wd-pick-arrow">›</span>
        </button>
      </div>
    </div>
    <template #footer>
      <div class="wd-footer">
        <el-button :disabled="!wdPickStack.length || wdPickLoading" @click="wdPickUp">上级目录</el-button>
        <div>
          <el-button @click="wdPickOpen = false">取消</el-button>
          <el-button type="primary" :disabled="wdPickLoading" @click="chooseWdRoot">选择当前目录</el-button>
        </div>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
/* ===== 双栏布局 ===== */
.settings-layout {
  display: flex;
  height: calc(100vh - 72px);
  overflow: hidden;
}
.settings-nav {
  width: 220px;
  flex-shrink: 0;
  padding: 14px 12px;
  overflow-y: auto;
}
.nav-divider {
  width: 1px;
  background: rgba(255,255,255,0.08);
  flex-shrink: 0;
}
.settings-content {
  flex: 1;
  overflow-y: auto;
  padding: 0 36px 40px 28px;
}
/* ===== 导航项 ===== */
.nav-item {
  display: flex;
  align-items: center;
  height: 52px;
  padding: 0 14px;
  border-radius: 12px;
  cursor: pointer;
  transition: background 0.14s, color 0.14s;
  margin-bottom: 2px;
}
.nav-item:hover { background: rgba(255,255,255,0.08); }
.nav-item.active { background: rgba(255,255,255,0.2); }
.nav-bar {
  width: 3px;
  height: 22px;
  border-radius: 2px;
  background: transparent;
  flex-shrink: 0;
  transition: background 0.14s;
}
.nav-item.active .nav-bar { background: var(--txt); }
.nav-label {
  font-size: 17px;
  color: var(--sub);
  margin-left: 14px;
  flex: 1;
  transition: color 0.14s;
}
.nav-item.active .nav-label { color: var(--txt); font-weight: 500; }
.nav-badge {
  font-size: 12px;
  color: var(--dim);
  background: rgba(255,255,255,0.1);
  padding: 2px 8px;
  border-radius: 10px;
}
/* ===== 分组标题 ===== */
.section-label {
  font-size: 12px;
  font-weight: 500;
  color: rgba(255,255,255,0.55);
  letter-spacing: 0.8px;
  padding: 18px 18px 8px;
}
/* ===== 内容卡片 ===== */
.card {
  background: var(--surface);
  border-radius: 14px;
  overflow: hidden;
}
/* ===== 行 ===== */
.srow {
  display: flex;
  align-items: center;
  min-height: 52px;
  padding: 0 18px;
  gap: 12px;
}
.srow-clickable { cursor: pointer; transition: background 0.14s; }
.srow-clickable:hover { background: rgba(255,255,255,0.08); }
.srow-left {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 3px;
}
.srow-right {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-shrink: 0;
  min-width: 0;
  width: 380px;
}
.srow-title { font-size: 16px; color: var(--txt); }
.srow-title.warn { color: var(--warn); }
.srow-val  { font-size: 13px; color: var(--selected); }
.srow-dim  { font-size: 13px; color: var(--dim); }
.srow-url  { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 380px; }
.arrow { font-size: 20px; color: var(--dim); margin-left: auto; flex-shrink: 0; }
.warn.srow-clickable:hover { background: rgba(255,100,100,0.08); }
/* ===== 分割线 ===== */
.sdiv { height: 1px; background: rgba(255,255,255,0.12); margin: 0 18px; }
/* ===== 子项（直播源列表等） ===== */
.schild {
  display: flex;
  align-items: center;
  height: 42px;
  padding: 0 18px 0 30px;
  cursor: pointer;
  transition: background 0.14s;
}
.schild:hover { background: rgba(255,255,255,0.06); }
.schild-hot { background: rgba(255,235,59,0.06); }
.schild-name { font-size: 15px; color: var(--txt); flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.schild-hot .schild-name { color: var(--selected); }
.schild-val { font-size: 13px; color: var(--dim); flex-shrink: 0; }
.schild-hot .schild-val { color: var(--selected); }
/* ===== 站源列表 ===== */
.site-row {
  display: flex;
  align-items: center;
  min-height: 58px;
  padding: 8px 18px 8px 30px;
  border-top: 1px solid rgba(255,255,255,0.08);
  gap: 12px;
}
.site-bar { flex-shrink: 0; }
.site-info { flex: 1; min-width: 0; }
.site-name { font-size: 15px; color: var(--txt); display: flex; align-items: center; gap: 8px; }
.site-meta { font-size: 12px; color: var(--dim); margin-top: 3px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 520px; }
.site-meta.warn { color: var(--warn); }
.speed-tag { font-size: 12px; padding: 1px 8px; border-radius: 10px; background: rgba(255,255,255,0.1); color: var(--dim); }
.speed-tag.ok   { color: #b7f0bc; background: rgba(183,240,188,0.1); }
.speed-tag.fail { color: var(--warn); background: rgba(255,100,100,0.1); }
.unusable-tag {
  font-size: 11px; color: var(--warn); border: 1px solid var(--warn);
  border-radius: 4px; padding: 1px 6px; flex-shrink: 0;
}
/* ===== 说明文字 ===== */
.note { font-size: 13px; color: var(--sub); line-height: 1.6; padding: 12px 18px 0; }
/* ===== 隐私块 ===== */
.privacy-block {
  padding: 12px 18px 16px 30px;
  font-size: 13px;
  color: var(--sub);
  line-height: 22px;
}
.privacy-block p { margin: 4px 0; }
/* ===== 网盘弹窗 ===== */
.wd-form { display: flex; flex-direction: column; gap: 10px; }
.wd-input { }
.warn-text { color: var(--warn); }
.wd-msg { font-size: 13px; color: var(--warn); margin: 0; }
.wd-msg.ok { color: #b7f0bc; }
.wd-hint { font-size: 12px; color: var(--dim); margin: -2px 0 0; line-height: 1.5; }
.wd-root-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.wd-root-row .el-input { flex: 1; min-width: 0; }
.wd-pick-crumb {
  font-size: 13px;
  color: var(--sub);
  padding: 0 0 10px;
  border-bottom: 1px solid var(--border);
  margin-bottom: 8px;
  word-break: break-all;
}
.wd-pick-list {
  max-height: 50vh;
  overflow-y: auto;
}
.wd-pick-row {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 10px 8px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--txt);
  text-align: left;
  cursor: pointer;
}
.wd-pick-row:hover { background: var(--card-hi); }
.wd-pick-icon { font-size: 18px; }
.wd-pick-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.wd-pick-arrow { color: var(--dim); font-size: 18px; }
.wd-pick-empty { color: var(--dim); text-align: center; padding: 30px 12px; font-size: 13px; }
.sync-row {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px 18px;
}
.sync-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  padding: 12px 18px 4px;
}

/* ===== 识别影视 ===== */
.srow-disabled {
  opacity: 0.55;
  cursor: default;
}
.srow-disabled .srow-title { color: var(--dim); }
.scan-tip {
  margin: 0 0 4px;
  font-size: 13px;
  line-height: 1.65;
  color: var(--sub);
}
.scan-field {
  display: flex;
  flex-direction: column;
  gap: 7px;
}
/* ===== 识别影视 ===== */
.srow-disabled {
  opacity: 0.55;
  cursor: default;
}
.srow-disabled .srow-title { color: var(--dim); }
.scan-tip {
  margin: 0 0 4px;
  font-size: 13px;
  line-height: 1.65;
  color: var(--sub);
}
.scan-field {
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.scan-label {
  font-size: 12px;
  letter-spacing: 0.06em;
  color: var(--sub);
}
.scan-cached {
  margin: 2px 0 0;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--dim);
}
.wd-footer { display: flex; justify-content: space-between; align-items: center; gap: 8px; }

/* ===== 订阅行（两段布局：名称行 + 输入行） ===== */
.srow-sub {
  flex-direction: column;
  align-items: stretch;
  gap: 10px;
  padding: 14px 18px;
  min-height: unset;
}
.srow-sub-head {
  display: flex;
  align-items: center;
  gap: 10px;
}
.sub-name {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.srow-sub-body {
  display: flex;
  gap: 8px;
  align-items: center;
}

/* 访问口令输入框：桌面端限宽，移动端拉满（见 media 查询） */
.token-input { max-width: 260px; }

/* ===== 移动端响应式 ===== */
@media (max-width: 640px) {
  /* 双栏布局 → 单栏（上方tab + 下方内容） */
  .settings-layout {
    flex-direction: column;
    height: auto;
    overflow: visible;
  }
  .nav-divider { display: none; }
  /* 导航横向滚动但要能看出可滚：加个右侧渐隐提示 */
  .settings-nav {
    width: 100%;
    padding: 8px 12px 4px;
    overflow-x: auto;
    overflow-y: hidden;
    display: flex;
    gap: 6px;
    white-space: nowrap;
    -webkit-overflow-scrolling: touch;
    scrollbar-width: none;
    /* 左右各留一点内阴影，暗示可以滑动 */
    mask-image: linear-gradient(to right, transparent 0, #000 6px, #000 calc(100% - 14px), transparent 100%);
    -webkit-mask-image: linear-gradient(to right, transparent 0, #000 6px, #000 calc(100% - 14px), transparent 100%);
  }
  .settings-nav::-webkit-scrollbar { display: none; }
  /* 导航项横排 tab 样式（高度 ≥44px 满足触控规范） */
  .nav-item {
    height: auto;
    min-height: 44px;
    padding: 10px 14px;
    border-radius: 22px;
    flex-shrink: 0;
    margin-bottom: 0;
    display: flex;
    align-items: center;
  }
  .nav-bar { display: none; }
  .nav-label { font-size: 14px; }
  .nav-badge { font-size: 10px; padding: 0 5px; margin-left: 4px; }

  .settings-content {
    padding: 4px 12px 40px 12px;
    overflow: visible;
  }
  .card { padding: 0; }

  /* ---- 设置行：手机上改为「标题在上、内容在下」的两段式 ----
     原来是 flex 单行，标题和右侧内容抢宽度：标题被压到 32~96px，
     右侧只剩 8px（箭头），完全没法看。 */
  .srow {
    padding: 12px 14px;
    min-height: 48px;
    flex-wrap: wrap;
    gap: 8px;
  }
  /* 标题区占满整行，右侧内容换到下一行 */
  .srow-left {
    flex: 1 1 100%;
    min-width: 0;
  }
  .srow-title {
    font-size: 15px;
    line-height: 1.45;
    /* 长标题允许折行，不要截断 */
    word-break: break-word;
  }
  .srow-val,
  .srow-dim {
    font-size: 12.5px;
    line-height: 1.5;
    word-break: break-word;
  }
  /* 允许长 URL / 长文本折行，不再用 ellipsis 单行截断 */
  .srow-url {
    max-width: 100%;
    white-space: normal;
    overflow: visible;
    text-overflow: clip;
    word-break: break-all;
  }

  /* 右侧/值区域：占满整行，左对齐 */
  .srow-right {
    flex: 1 1 100%;
    width: auto;
    min-width: 0;
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
  }
  .srow-right .el-input,
  .srow-right .el-select { width: 100% !important; max-width: 100% !important; }
  /* 访问口令输入框：手机上直接占满一行（内联 max-width 已移除） */
  .token-input { max-width: 100% !important; width: 100%; }
  .srow-right .el-button { width: 100%; margin-left: 0 !important; }

  /* 纯值型行（如「版本 v1.10.0」）：值紧跟标题下方，不浪费一整行 */
  .srow > .srow-val,
  .srow > .srow-dim {
    flex: 1 1 100%;
  }

  /* 只有「标题 + 箭头」的行（如导出备份、测速排行）：
     保持单行，标题占满、箭头贴右，不要换行。 */
  .srow > .srow-title:first-child {
    flex: 1 1 auto;
    min-width: 0;
  }
  .srow > .arrow {
    margin-left: auto;
    flex-shrink: 0;
    align-self: center;
  }

  /* 带 srow-left 的行（标题+副标题，右侧箭头）：
     箭头绝对定位贴右居中，标题区占满整行，避免箭头掉到第二行。
     :has() 在 Safari 15.4+ / Chrome 105+ 都有，降级时箭头会自然落到
     标题下方右侧 —— 仍可点，只是略占空间。 */
  .srow:has(> .srow-left) {
    position: relative;
    padding-right: 34px;
  }
  .srow:has(> .srow-left) > .arrow {
    position: absolute;
    right: 14px;
    top: 50%;
    transform: translateY(-50%);
    margin: 0;
  }

  .section-label { padding: 14px 14px 6px; }
  .srow-sub { padding: 12px 14px; }
  .srow-sub-head { flex-wrap: wrap; gap: 8px; }
  .srow-sub-body {
    flex-direction: column;
    align-items: stretch;
    flex-wrap: nowrap;
    width: 100%;
  }
  .srow-sub-body .el-input { width: 100% !important; }
  .srow-sub-body .el-button { width: 100%; margin-left: 0 !important; }
  .sub-name { white-space: normal; word-break: break-word; }

  /* 站源列表在手机上紧凑 */
  .site-meta { max-width: none; word-break: break-all; }
  .site-row { padding: 10px 14px; }
  .site-name { font-size: 14px; }

  /* 主题切换按钮：加大触控区 */
  .theme-chips { gap: 8px; width: 100%; }
  .theme-chips .chip {
    min-height: 40px;
    padding: 0 16px;
    display: inline-flex;
    align-items: center;
  }

  /* 说明文字：手机上左右留白小一点 */
  .note { padding-left: 14px !important; padding-right: 14px !important; }

  /* 隐私条款块 */
  .privacy-block { padding: 12px 14px 14px; font-size: 13px; line-height: 1.7; }

  /* 站源的小按钮（订阅/导入/保存）拉到 40px 高 */
  .srow .el-button--small,
  .srow-sub-body .el-button--small {
    min-height: 40px;
    padding: 0 16px;
  }
  .srow .el-input--small .el-input__wrapper { min-height: 40px; }
}
.theme-chips { display: flex; gap: 6px; flex-wrap: wrap; }
.theme-chips .chip { cursor: pointer; }
.theme-chips .chip.active { background: var(--selected); color: #000; }
</style>
