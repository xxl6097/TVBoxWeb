<script setup lang="ts">
import { ref, computed, nextTick, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, humanizeApiError, imgUrl } from '@/api'
import { useAppStore } from '@/stores/app'
import { usePlayerStore } from '@/stores/player'
import { splitLines } from '@/utils/lines'
import type { Vod, Line } from '@/types'
import TopBar from '@/components/TopBar.vue'
import ErrorState from '@/components/ErrorState.vue'
import SkeletonList from '@/components/SkeletonList.vue'

const route = useRoute()
const router = useRouter()
const app = useAppStore()
const player = usePlayerStore()

const siteKey = route.query.site as string
const siteName = (route.query.siteName as string) || ''
const vodId = route.query.id as string
// 片名：源站失效后用它在现存源里重新搜。从首页「继续观看」跳过来时会带上，
// 直接输地址进来时没有，此时只能让用户自己搜。
const vodName = (route.query.name as string) || ''
// 源站已不在配置里（不可恢复错误），用于换成「搜索/清理」出口
const siteMissing = ref(false)

const vod = ref<Vod | null>(null)
const lines = ref<Line[]>([])
const curLine = ref(0)
const expanded = ref(false)
const isFav = ref(false)
const reverse = ref(false)
const loading = ref(true)
const loadError = ref('')

// 上次看到的集（用于定位）
const watchedEp = ref(-1)
// 已看过的所有集（分集管理）
const watchedEps = ref<Set<number>>(new Set())
// 上次播放进度（毫秒），用于续播
const histPos = ref(0)
const posterFailed = ref(false)
const epsEl = ref<HTMLElement | null>(null)

async function loadDetail() {
  loading.value = true
  loadError.value = ''
  siteMissing.value = false
  try {
    const detail = await api.vodDetail(siteKey, vodId)
    vod.value = detail
    lines.value = splitLines(detail.from, detail.playUrl)
    // 默认线路：优先选第一条「直链」线路（网页地址播不出，真流在后面）
    if (lines.value.length) {
      const dIdx = lines.value.findIndex((l) => l.direct)
      curLine.value = dIdx >= 0 ? dIdx : 0
    }
  } catch (e: any) {
    // 源站不存在是「不可恢复」错误：重试多少次都是同一个结果。
    // 单独识别出来，换成可操作的出口（按片名去现存源里重新找）。
    if (e?.code === 'ERR_SITE' || /站源不存在/.test(String(e?.message || ''))) {
      siteMissing.value = true
      loadError.value = `源站「${siteName || siteKey}」已不在当前配置里。可能是订阅换了、或该源已被下线。`
      return
    }
    loadError.value = humanizeApiError(e)
    app.showTip('详情加载失败：' + humanizeApiError(e))
  } finally {
    loading.value = false
  }
}

/** 按片名去搜索，让用户从现存的源里重新挑一个 */
function searchByTitle() {
  const kw = vodName || ''
  router.push({ name: 'search', query: kw ? { kw } : {} })
}

/** 顺手把这条已失效的历史记录清掉，避免下次再点进来 */
async function dropHistory() {
  try {
    await api.removeHistory({ siteKey, vodId } as any)
    app.showTip('已从观看记录中移除')
    router.back()
  } catch {
    app.showTip('移除失败，可在「观看记录」里手动删除')
  }
}

onMounted(async () => {
  await loadDetail()
  try {
    const favs = await api.favorites()
    isFav.value = favs.some((f) => f.siteKey === siteKey && f.vodId === vodId)
  } catch {
    /* ignore */
  }
  try {
    const hist = await api.history()
    const h = hist.find((x) => x.siteKey === siteKey && x.vodId === vodId)
    if (h) {
      // 历史里的 from 是上次播放的线路名。先切回同一条线路，再用集名校正集号：
      // 只按 epIndex 套默认线路，多线路集数/顺序不同时会续到错误一集。
      const lineIdx = h.from ? lines.value.findIndex((l) => l.name === h.from) : -1
      if (lineIdx >= 0) curLine.value = lineIdx
      let epIndex = h.epIndex
      const line = lines.value[curLine.value]
      if (line && h.epName) {
        const byName = line.eps.findIndex((e) => e.name === h.epName)
        if (byName >= 0) epIndex = byName
      }
      watchedEp.value = epIndex
      watchedEps.value = new Set(h.watchedEps?.length ? h.watchedEps : [epIndex])
      histPos.value = h.pos || 0
      await nextTick()
      scrollToWatchedEp()
    }
  } catch {
    /* ignore */
  }
})

/** 把剧集框滚到上次观看的那一集，长剧不用手动翻。 */
function scrollToWatchedEp() {
  if (watchedEp.value < 0) return
  const el = epsEl.value
  const line = lines.value[curLine.value]
  if (!el || !line) return
  const displayIdx = reverse.value ? line.eps.length - 1 - watchedEp.value : watchedEp.value
  const child = el.children[displayIdx] as HTMLElement | undefined
  if (!child) return
  const cr = child.getBoundingClientRect()
  const er = el.getBoundingClientRect()
  el.scrollTop += cr.top - er.top - (er.height - cr.height) / 2
}

function playFirst() {
  const line = lines.value[curLine.value]
  if (!line || !line.eps.length) return
  play(reverse.value ? line.eps.length - 1 : 0, false)
}

const eps = computed(() => {
  if (!lines.value.length) return []
  const list = lines.value[curLine.value].eps
  return reverse.value ? [...list].reverse() : list
})

// 倒序时显示下标要换算回真实集下标
function isWatched(displayIdx: number): boolean {
  const line = lines.value[curLine.value]
  if (!line) return false
  const realIdx = reverse.value ? line.eps.length - 1 - displayIdx : displayIdx
  return watchedEps.value.has(realIdx)
}

const meta = computed(() => {
  if (!vod.value) return ''
  // 主演在模板里单独一行渲染，这里不要重复拼进去
  const parts = [vod.value.typeName, vod.value.year, vod.value.area, vod.value.remark].filter(Boolean)
  return parts.join(' · ') || '暂无资料'
})

function toggleFav() {
  if (!vod.value) return
  const f = {
    siteKey,
    siteName: vod.value.siteName || siteName,
    vodId,
    name: vod.value.name,
    pic: vod.value.pic
  }
  api.toggleFavorite(f).then((r) => {
    isFav.value = r.added
    app.showTip(r.added ? '已加入收藏' : '已取消收藏')
  })
}

function play(epIndex: number, resume = false) {
  if (!vod.value || !lines.value.length) return
  const line = lines.value[curLine.value]
  const realIndex = reverse.value ? line.eps.length - 1 - epIndex : epIndex
  const ep = line.eps[realIndex]
  if (!ep) return
  // 把整条线路的剧集写入播放列表，播放页才能「上一集/下一集」
  player.set(
    line.eps.map((e) => ({ name: e.name, url: e.url, urls: [...e.urls] })),
    realIndex,
    vod.value.name,
    false,
    false
  )
  // 续播：播放上次看到的集时，从上次进度继续
  if (resume && realIndex === watchedEp.value && histPos.value > 0) {
    player.seek = histPos.value
  } else {
    player.seek = 0
  }
  router.push({
    name: 'play',
    query: {
      url: ep.url,
      title: `${vod.value.name} ${ep.name}`,
      site: siteKey,
      id: vodId,
      name: vod.value.name,
      pic: vod.value.pic || '',
      siteName: vod.value.siteName || '',
      from: line.name,
      epIndex: String(realIndex),
      vodTitle: vod.value.name,
      lineIdx: String(curLine.value),
      direct: line.direct ? '1' : '0'
    }
  })
}

// 续播上次进度
function resumePlay() {
  if (watchedEp.value < 0) return
  // 找到上次看的集在显示列表中的位置
  const line = lines.value[curLine.value]
  if (!line) return
  const displayIdx = reverse.value ? line.eps.length - 1 - watchedEp.value : watchedEp.value
  play(displayIdx, true)
}
</script>

<template>
  <div class="page">
    <TopBar />
    <div class="back" @click="router.back()">‹ 返回</div>

    <!-- 加载中：骨架屏 -->
    <div v-if="loading" class="detail-loading">
      <div class="left">
        <div class="skeleton-poster"></div>
      </div>
      <div class="right">
        <div class="skeleton-title"></div>
        <div class="skeleton-meta"></div>
        <div class="skeleton-meta"></div>
        <div class="skeleton-content"></div>
        <div class="skeleton-content"></div>
        <div class="skeleton-content short"></div>
      </div>
    </div>

    <!-- 详情内容 -->
    <!-- 源站已失效：重试必然再失败，所以不给「重新加载」，改成两个能真解决问题的出口 -->
    <ErrorState
      v-else-if="loadError && siteMissing"
      title="源站已失效"
      :message="loadError"
      retry-hidden
    >
      <template #actions>
        <el-button size="small" type="primary" @click="searchByTitle">按片名搜索其他源</el-button>
        <el-button size="small" @click="dropHistory">移除这条记录</el-button>
      </template>
    </ErrorState>
    <ErrorState v-else-if="loadError" :message="loadError" @retry="loadDetail" />

    <div v-else-if="vod" class="detail">
      <div class="left">
        <div class="poster">
          <img v-if="!posterFailed && vod.pic" :src="imgUrl(vod.pic)" :alt="vod.name" @error="posterFailed = true" />
          <div v-else class="ph">
            <span class="ph-char">{{ vod.name ? vod.name[0] : '影' }}</span>
            <span class="ph-name">{{ vod.name }}</span>
          </div>
        </div>
      </div>
      <div class="right">
        <h1 class="title">{{ vod.name }}</h1>
        <div v-if="meta" class="meta">{{ meta }}</div>
        <div v-if="vod.actor" class="meta">主演：{{ vod.actor }}</div>
        <div v-if="vod.director" class="meta">导演：{{ vod.director }}</div>

        <div v-if="vod.content" class="content" :class="{ expanded }">
          {{ vod.content }}
        </div>
        <el-button v-if="vod.content" link class="toggle" @click="expanded = !expanded">
          {{ expanded ? '收起' : '展开' }}
        </el-button>

        <div class="actions">
          <el-button v-if="histPos > 0" type="primary" @click="resumePlay">
            继续播放{{ watchedEp >= 0 ? ' · 第' + (watchedEp + 1) + '集' : '' }}
          </el-button>
          <!-- 没有历史时也要有主播放按钮：否则首屏只有「收藏」，用户得先往下找剧集 -->
          <el-button v-else type="primary" :disabled="!lines.length" @click="playFirst">
            播放
          </el-button>
          <el-button @click="toggleFav">{{ isFav ? '已收藏' : '收藏' }}</el-button>
        </div>
      </div>
    </div>

    <!-- 线路 -->
    <div v-if="lines.length" class="lines">
      <div class="lines-head">
        <span class="lines-label">线路</span>
        <div class="lines-tabs">
          <span
            v-for="(l, i) in lines"
            :key="i"
            class="chip"
            :class="{ active: curLine === i }"
            @click="curLine = i"
          >
            {{ l.name }}{{ l.direct ? '' : ' ·解析' }}
          </span>
        </div>
      </div>

      <!-- 剧集 -->
      <div class="eps-head">
        <span class="eps-title">剧集</span>
        <span class="eps-count">共 {{ lines[curLine].eps.length }} 集</span>
        <span v-if="lines[curLine].eps.length > 32" class="eps-hint">· 可上下滚动查看更多</span>
        <span v-if="watchedEp >= 0" class="eps-seen">上次看到第 {{ watchedEp + 1 }} 集</span>
        <span v-if="watchedEps.size" class="eps-seen">· 已看 {{ watchedEps.size }} 集</span>
        <span class="eps-order" @click="reverse = !reverse">{{ reverse ? '正序' : '倒序' }}</span>
      </div>
      <div ref="epsEl" class="eps">
        <span
          v-for="(ep, i) in eps"
          :key="i"
          class="ep-chip"
          :class="{ watched: isWatched(i) }"
          @click="play(i)"
        >
          {{ ep.name }}
        </span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.back {
  padding: 8px 24px;
  color: var(--sub);
  cursor: pointer;
  font-size: 15px;
}
.detail {
  display: flex;
  gap: 24px;
  padding: 8px 24px 24px;
}
.poster {
  width: 220px;
  aspect-ratio: 2 / 3;
  border-radius: var(--radius);
  overflow: hidden;
  background: var(--card);
  flex-shrink: 0;
}
.poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.poster .ph {
  width: 100%;
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  background: linear-gradient(160deg, #26242b 0%, #1c1b1f 100%);
  padding: 12px;
  text-align: center;
}
.poster .ph .ph-char {
  font-size: 56px;
  font-weight: 700;
  color: rgba(255, 255, 255, 0.18);
  line-height: 1;
}
.poster .ph .ph-name {
  font-size: 13px;
  color: rgba(255, 255, 255, 0.5);
  word-break: break-all;
}
.right {
  flex: 1;
  min-width: 0;
}
.title {
  margin: 0 0 12px;
  font-size: 26px;
}
.meta {
  color: var(--sub);
  font-size: 14px;
  margin-bottom: 6px;
}
.content {
  color: var(--sub);
  font-size: 14px;
  line-height: 1.6;
  margin-top: 12px;
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.content.expanded {
  -webkit-line-clamp: unset;
}
.toggle {
  padding: 0;
  color: var(--selected);
}
.actions {
  margin-top: 16px;
}
.lines {
  padding: 0 24px 24px;
}
.lines-head {
  display: flex;
  align-items: center;
  gap: 16px;
  margin-bottom: 14px;
}
.lines-label {
  font-size: 16px;
  font-weight: 600;
}
.lines-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  flex: 1;
}
.eps-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;
}
.eps-title {
  font-size: 16px;
  font-weight: 600;
}
.eps-count {
  font-size: 13px;
  color: var(--dim);
}
.eps-hint {
  font-size: 12px;
  color: var(--dim);
}
.eps-seen {
  font-size: 13px;
  color: var(--selected);
}
.eps-order {
  margin-left: auto;
  font-size: 13px;
  color: var(--sub);
  cursor: pointer;
}
.eps-order:hover {
  color: var(--txt);
}
.eps {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(120px, 1fr));
  gap: 8px;
  max-height: 220px;
  overflow-y: auto;
}
.ep-chip {
  padding: 8px 12px;
  border-radius: var(--radius-sm);
  background: var(--white-15);
  font-size: 13px;
  text-align: center;
  cursor: pointer;
  transition: all 0.14s;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ep-chip:hover {
  background: var(--card-hi);
}
.ep-chip.watched {
  color: var(--selected);
  border: 1px solid var(--selected);
}

/* ===== 移动端响应式 ===== */
@media (max-width: 640px) {
  .back { padding: 8px 16px; }
  /* 海报+详情从水平双栏 → 垂直单栏 */
  .detail {
    flex-direction: column;
    gap: 16px;
    padding: 8px 16px 16px;
  }
  .poster {
    width: 100%;
    max-width: 200px;
    align-self: center;
  }
  .title { font-size: 20px; }
  /* 剧集网格：手机 3 列 */
  .eps { grid-template-columns: repeat(3, 1fr); }
  /* 操作按钮换行 */
  .lines-head, .eps-head {
    flex-wrap: wrap;
    gap: 8px;
  }
  /* 线路 tab 横滑 */
  .lines-tabs {
    overflow-x: auto;
    white-space: nowrap;
    flex-wrap: nowrap;
    padding-bottom: 4px;
  }
  /* 骨架屏移动端 */
  .detail-loading {
    flex-direction: column;
    padding: 0 12px;
  }
  .detail-loading .left {
    width: 100%;
    max-width: 200px;
    margin: 0 auto;
  }
}

/* 详情页骨架屏 */
@keyframes shimmer {
  0% { background-position: -200% 0; }
  100% { background-position: 200% 0; }
}

.detail-loading {
  display: flex;
  gap: 24px;
  padding: 0 24px;
}

.detail-loading .left {
  width: 240px;
  flex-shrink: 0;
}

.detail-loading .right {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.skeleton-poster {
  aspect-ratio: 2 / 3;
  border-radius: var(--radius);
  background: linear-gradient(90deg, var(--card) 25%, var(--card-hi) 50%, var(--card) 75%);
  background-size: 200% 100%;
  animation: shimmer 1.4s infinite;
}

.skeleton-title {
  height: 32px;
  width: 60%;
  border-radius: 6px;
  background: linear-gradient(90deg, var(--card) 25%, var(--card-hi) 50%, var(--card) 75%);
  background-size: 200% 100%;
  animation: shimmer 1.4s infinite;
}

.skeleton-meta {
  height: 16px;
  width: 40%;
  border-radius: 4px;
  background: linear-gradient(90deg, var(--card) 25%, var(--card-hi) 50%, var(--card) 75%);
  background-size: 200% 100%;
  animation: shimmer 1.4s infinite 0.2s;
}

.skeleton-content {
  height: 14px;
  width: 100%;
  border-radius: 4px;
  background: linear-gradient(90deg, var(--card) 25%, var(--card-hi) 50%, var(--card) 75%);
  background-size: 200% 100%;
  animation: shimmer 1.4s infinite 0.4s;
}

.skeleton-content.short {
  width: 70%;
}
</style>
