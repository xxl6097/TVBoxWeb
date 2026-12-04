<script setup lang="ts">
import { ref, onMounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, humanizeApiError, imgUrl } from '@/api'
import { useAppStore } from '@/stores/app'
import { autoSwitchAndPlay } from '@/utils/autoSwitchFlow'
import { fmtMs } from '@/utils/format'
import type { Vod, HistItem, Category } from '@/types'
import TopBar from '@/components/TopBar.vue'
import VodGrid from '@/components/VodGrid.vue'
import SkeletonList from '@/components/SkeletonList.vue'
import ErrorState from '@/components/ErrorState.vue'

const router = useRouter()
const app = useAppStore()

const history = ref<HistItem[]>([])
const feed = ref<Vod[]>([])
const feedSummary = ref('')
const loading = ref(true)
const loadError = ref('')
const hasSites = ref(false)
const confirmClear = ref(false)
let confirmTimer = 0

// 首页分类导航：取第一个可用站源的顶层分类
const cats = ref<Category[]>([])
const catSiteKey = ref('')

async function loadCats() {
  try {
    const sites = await api.sites()
    const usable = sites.filter((s) => s.usable)
    if (!usable.length) return
    catSiteKey.value = usable[0].key
    const all = await api.categories(usable[0].key)
    cats.value = all.filter((c) => c.pid === '' && c.id !== '').slice(0, 12)
  } catch {
    /* ignore */
  }
}

function goCat(tid: string) {
  router.push({ name: 'vod', query: { site: catSiteKey.value, tid } })
}

// 当前配置里存在的站源 key 集合。
// 继续观看里存的 siteKey 可能已经不在配置里了（订阅换了、站源被下线），
// 这类记录点进去只会得到「站源不存在」。这里先算出来，卡片上打标记，
// 免得用户一条条点、一条条失败。
//
// null = 还没拉到站点列表，此时不做任何判定（否则首页刚进来会全标失效）。
// 注意不能拿「空集合」当未加载：用户真的一个站都没配时集合本来就空，
// 那时所有历史都该算失效 —— 这两个状态必须分开。
const liveSiteKeys = ref<Set<string> | null>(null)
/** 该条历史是否还能播（源站仍在配置里）。网盘记录永远算有效。 */
function isDeadHist(h: HistItem): boolean {
  if (h.siteKey === 'webdav') return false
  if (!liveSiteKeys.value) return false // 还没拿到站点列表，先不误判
  return !liveSiteKeys.value.has(h.siteKey)
}

async function loadFeed() {
  loadError.value = ''
  try {
    // 网盘历史和点播历史是两套存储（/api/webdav/history vs /api/history）。
    // 首页「继续观看」原来只读后者，所以在网盘里看过的片子在这里永远看不到，
    // 用户会以为「网盘没记录播放历史」。这里把两边合并，按时间倒序。
    const [h, f, wd, sites] = await Promise.all([
      api.history(),
      api.feed(),
      api.webdavHistory().catch(() => []),
      // 失败时给 null（而不是 []）：空数组是「一个站都没配」的合法结果，
      // 两者语义不同 —— 前者不该判定，后者所有历史都算失效。
      api.sites().catch(() => null)
    ])
    // 站源校验：usable 与否不影响「能打开详情」，只看 key 还在不在配置里。
    // 只有真的拿到了列表才赋值 —— 请求失败时保持 null，避免把所有记录误标失效。
    if (Array.isArray(sites)) {
      liveSiteKeys.value = new Set(sites.map((s: any) => s.key))
    }
    // 过滤掉影片名为空的记录（来自旧格式或测试遗留）
    const normal = h.filter((x: HistItem) => x.name && x.name.trim())
    // 网盘记录转成首页卡片能用的形状。用 siteKey='webdav' 做标记，
    // 点击时走网盘续播而不是跳详情页。
    const wdItems: HistItem[] = (wd || [])
      .filter((x: any) => x.vodName && x.pos > 0)
      .map((x: any) => ({
        siteKey: 'webdav',
        siteName: x.srcName || '网盘',
        vodId: `${x.srcId}:${x.vodName}`,
        name: x.vodName,
        pic: '',
        epName: x.epName || '',
        epIndex: x.epIndex,
        from: '',
        pos: x.pos,
        dur: x.dur || 0,
        time: x.time || 0
      } as HistItem))
    history.value = [...normal, ...wdItems].sort((a, b) => (b.time || 0) - (a.time || 0))
    feed.value = f.feed
    feedSummary.value = f.summary
  } catch (e: any) {
    loadError.value = humanizeApiError(e)
  } finally {
    loading.value = false
  }
}

async function reloadFeed() {
  loading.value = true
  await loadFeed()
}

onMounted(async () => {
  await app.loadStatus()
  hasSites.value = (app.status?.totalSites ?? 0) > 0
  await loadFeed()
  loadCats()
  // 到期自动抓一轮（后台）。不要每次进首页都触发：
  // 十分钟内已经抓过就用现有 feed，避免反复回首页把爬虫一直拉起来。
  const lastCrawl = app.status?.lastCrawl || 0
  if (!lastCrawl || Date.now() / 1000 - lastCrawl > 600) {
    api.triggerCrawl().catch(() => {})
  }
})

// 监听订阅/站源变更信号，自动重载 Feed 和状态
watch(() => app.feedVersion, async () => {
  loading.value = true
  await app.loadStatus()
  hasSites.value = (app.status?.totalSites ?? 0) > 0
  await loadFeed()
})

// 进度钳制：>0.99 视为看完（不再显示继续观看），<0.02 抬到 0.02（区分「刚开始看」与「没看过」）
function histRatio(h: HistItem): number {
  if (!h.dur || h.dur <= 0 || h.pos <= 0) return 0
  const r = h.pos / h.dur
  if (r > 0.99) return 0
  return r < 0.02 ? 0.02 : r
}

function progressOf(h: HistItem): number {
  return histRatio(h)
}

// 相对时间
function ago(ms: number): string {
  if (!ms) return ''
  const diff = Date.now() - ms
  const m = Math.floor(diff / 60000)
  if (m < 1) return '刚刚'
  if (m < 60) return m + ' 分钟前'
  const hh = Math.floor(m / 60)
  if (hh < 24) return hh + ' 小时前'
  const d = Math.floor(hh / 24)
  return d + ' 天前'
}

function continueVods(): Vod[] {
  return history.value
    .filter((h) => h.pos > 0)
    .slice(0, 20)
    .map((h) => ({
      id: h.vodId,
      name: h.name,
      pic: h.pic,
      remark: '',
      year: '',
      area: '',
      actor: '',
      director: '',
      content: '',
      typeName: '',
      from: h.from,
      playUrl: '',
      siteKey: h.siteKey,
      siteName: h.siteName
    }))
}

/** 正在换源的那条记录 key，用于连点保护 */
const switchingKey = ref('')

function openHistory(h: HistItem) {
  // 网盘记录没有点播详情页，直接交给网盘页的续播流程：
  // WebdavView 支持 ?continue=<srcId>:<vodName> 自动续播。
  if (h.siteKey === 'webdav') {
    router.push({ name: 'webdav', query: { continue: h.vodId } })
    return
  }
  // 源站已经不在了：直接自动换源 —— 按片名在现存源里找同一部、定位同一集，
  // 并把原来的进度带过去。找不到才降级到搜索页（由 autoSwitchAndPlay 处理）。
  if (isDeadHist(h)) {
    autoSwitchAndPlay(h, { push: router.push, tip: app.showTip, switchingKey })
    return
  }
  // 带上片名：万一跳过去才发现源已失效，详情页能直接用它在别的源里搜
  router.push({
    name: 'detail',
    query: { site: h.siteKey, siteName: h.siteName, id: h.vodId, name: h.name }
  })
}

async function removeHist(h: HistItem) {
  if (h.siteKey === 'webdav') {
    const [srcId, ...rest] = h.vodId.split(':')
    await api.removeWdHistory({ srcId, vodName: rest.join(':') })
    await loadFeed()
    app.showTip('已删除「' + h.name + '」')
    return
  }
  await api.removeHistory(h)
  await loadFeed()
  app.showTip('已删除「' + h.name + '」')
}

async function clearHist() {
  if (!history.value.length) return
  if (!confirmClear.value) {
    confirmClear.value = true
    app.showTip(`再点一次确认清空（共 ${history.value.length} 条）`)
    if (confirmTimer) clearTimeout(confirmTimer)
    confirmTimer = window.setTimeout(() => (confirmClear.value = false), 6000)
    return
  }
  confirmClear.value = false
  if (confirmTimer) clearTimeout(confirmTimer)
  const n = history.value.length
  // 两套历史都要清，否则点「清空」后网盘那几条还留在列表里
  await Promise.all([
    api.clearHistory().catch(() => {}),
    api.clearWebdavHistory().catch(() => {})
  ])
  history.value = []
  app.showTip('已清空 ' + n + ' 条记录')
}

// 内容更新进度
const updating = ref(false)
const updatePct = ref(0)
let updateTimer = 0

function refresh() {
  if (updating.value) return
  api.triggerCrawl().then(() => {
    updating.value = true
    updatePct.value = 0
    // 轮询进度，直到抓取完成
    updateTimer = window.setInterval(async () => {
      try {
        const r = await api.crawlSummary()
        if (r.total > 0) {
          updatePct.value = Math.min(100, Math.round((r.processed / r.total) * 100))
        }
        if (!r.running) {
          clearInterval(updateTimer)
          updating.value = false
          updatePct.value = 0
          await loadFeed()
          app.showTip(r.summary || '更新完成')
        }
      } catch {
        /* ignore */
      }
    }, 800)
  })
}
</script>

<template>
  <div class="page">
    <TopBar />

    <!-- 分类导航 -->
    <div v-if="cats.length" class="cat-nav">
      <span
        v-for="c in cats"
        :key="c.id"
        class="cat-chip"
        @click="goCat(c.id)"
      >{{ c.name }}</span>
    </div>

    <!-- 继续观看 -->
    <template v-if="loading">
      <div class="section-title">继续观看</div>
      <SkeletonList type="wide" :count="6" />
    </template>
    <template v-else-if="history.length">
      <div class="section-title">
        继续观看
        <span class="count">{{ history.length }} 部</span>
        <div class="title-right">
          <span class="more" :class="{ danger: confirmClear }" @click="clearHist">{{ confirmClear ? '确认清空？' : '清空' }}</span>
          <span class="more" @click="router.push('/history')">全部 ›</span>
        </div>
      </div>
      <div class="continue-row">
        <div
          v-for="h in history.slice(0, 20)"
          :key="h.siteKey + h.vodId"
          class="continue-item"
          :class="{ dead: isDeadHist(h) }"
          :title="isDeadHist(h) ? `源站「${h.siteName || h.siteKey}」已失效，点击按片名重新搜索` : ''"
          @click="openHistory(h)"
        >
          <div class="poster">
            <img v-if="h.pic" :src="imgUrl(h.pic)" :alt="h.name" loading="lazy" />
            <!-- 网盘记录没有封面图，用图标占位，避免一片空白让人以为加载失败 -->
            <div v-else class="poster-ph" aria-hidden="true">
              <span>{{ h.siteKey === 'webdav' ? '☁' : '🎬' }}</span>
            </div>
            <div v-if="histRatio(h) > 0" class="progress"><div class="bar" :style="{ width: histRatio(h) * 100 + '%' }"></div></div>
            <div class="ep">{{ h.epName || '继续观看' }}</div>
            <!-- 源站已不在配置里：直接标出来，并提示点了会改走搜索 -->
            <div v-if="isDeadHist(h)" class="dead-badge">源已失效</div>
            <div class="del" @click.stop="removeHist(h)">✕</div>
          </div>
          <div class="name">{{ h.name }}</div>
          <div class="c-meta">
            <span v-if="h.epName">{{ h.epName }} · </span>
            <span v-if="isDeadHist(h)" class="dead-hint">换源可继续</span>
            <span v-else-if="histRatio(h) > 0">已看 {{ Math.round(histRatio(h) * 100) }}%</span>
            <span v-if="ago(h.time)"> · {{ ago(h.time) }}</span>
          </div>
        </div>
      </div>
    </template>

    <!-- 最近更新 -->
    <div class="section-title">
      最近更新
      <span v-if="feed.length" class="count">{{ feed.length }} 条</span>
      <span v-if="feedSummary" class="summary">{{ feedSummary }}</span>
      <span class="more" :class="{ updating }" @click="refresh">{{ updating ? `更新中 ${updatePct}%` : '更新 ›' }}</span>
    </div>
    <ErrorState
      v-if="loadError"
      title="首页内容加载失败"
      :message="loadError"
      @retry="reloadFeed"
    />
    <template v-else>
      <VodGrid :vods="feed" :loading="loading" hide-empty />
      <div v-if="!loading && !feed.length" class="empty">
        <template v-if="hasSites">
          <p>暂无内容，正在拉取最新影片…</p>
          <p class="hint">也可以点上方「点播」按分类浏览，或到「设置 → 内容更新 → 立即更新」</p>
        </template>
        <template v-else>
          <p>暂无内容</p>
          <p class="hint">可以进「设置」点「订阅」，一个链接同时导入点播 + 直播源</p>
          <el-button type="primary" @click="router.push('/settings')">去订阅</el-button>
        </template>
      </div>
    </template>
  </div>
</template>

<style scoped>
.cat-nav {
  display: flex;
  gap: 8px;
  padding: 4px 24px 16px;
  overflow-x: auto;
  flex-wrap: wrap;
}
.cat-chip {
  padding: 5px 14px;
  border-radius: 16px;
  font-size: 13px;
  color: var(--sub);
  background: var(--card);
  cursor: pointer;
  white-space: nowrap;
  transition: all 0.14s;
}
.cat-chip:hover {
  color: var(--txt);
  background: var(--card-hi);
}
.more.updating {
  color: var(--live, #ff6b6b);
  cursor: default;
}
.continue-row {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
  gap: 16px;
  padding: 0 24px;
}
.continue-item {
  cursor: pointer;
}
/* 源站已失效的记录：整体压低存在感，但不隐藏 ——
   用户还可能想按片名去别的源里找。 */
.continue-item.dead .poster {
  filter: grayscale(0.85);
  opacity: 0.72;
}
.continue-item.dead .name {
  color: var(--dim);
}
.dead-badge {
  position: absolute;
  left: 6px;
  top: 6px;
  padding: 2px 7px;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.72);
  color: var(--warn);
  font-size: 11px;
  font-weight: 600;
  line-height: 1.5;
  backdrop-filter: blur(4px);
  pointer-events: none;
}
.dead-hint {
  color: var(--warn);
}
.continue-item .poster {
  position: relative;
  aspect-ratio: 16 / 9;
  border-radius: var(--radius);
  overflow: hidden;
  background: var(--card);
  border: 2px solid transparent;
}
.continue-item:hover .poster {
  border-color: var(--txt);
}
.poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
/* 网盘记录没有封面：给个居中图标占位 */
.poster-ph {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 30px;
  opacity: 0.55;
}
.progress {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 4px;
  background: rgba(255, 255, 255, 0.2);
}
.progress .bar {
  height: 100%;
  background: var(--live);
}
.ep {
  position: absolute;
  right: 6px;
  bottom: 6px;
  font-size: 11px;
  color: #fff;
  background: rgba(0, 0, 0, 0.5);
  padding: 2px 6px;
  border-radius: 4px;
}
.del {
  position: absolute;
  right: 6px;
  top: 6px;
  width: 24px;
  height: 24px;
  border-radius: 50%;
  background: rgba(0, 0, 0, 0.6);
  display: flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  font-size: 12px;
  opacity: 0;
  transition: opacity 0.14s;
}
.continue-item:hover .del {
  opacity: 1;
}
.del:hover {
  background: var(--live);
}
.name {
  margin-top: 6px;
  font-size: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.c-meta {
  font-size: 12px;
  color: var(--dim);
  margin-top: 2px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.summary {
  font-size: 12px;
  color: var(--dim);
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.title-right {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 12px;
}
/* 取消 .more 自带的 margin-left: auto，由父容器统一控制 */
.title-right .more {
  margin-left: 0;
}
.more.danger {
  color: var(--warn);
}
.empty {
  text-align: center;
  padding: 80px 24px;
  color: var(--dim);
}
.empty .hint {
  font-size: 13px;
  margin-bottom: 16px;
}

/* 移动端 */
@media (max-width: 640px) {
  .continue-row {
    grid-template-columns: repeat(2, 1fr);
    gap: 10px;
    padding: 0 12px;
  }
  /* 移动端删除按钮始终可见（hover 在触摸屏无效） */
  .del {
    opacity: 1;
  }
}
</style>
