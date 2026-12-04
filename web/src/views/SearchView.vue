<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, humanizeApiError, imgUrl, searchStream } from '@/api'
import { useAppStore } from '@/stores/app'
import type { Vod } from '@/types'
import TopBar from '@/components/TopBar.vue'
import VodGrid from '@/components/VodGrid.vue'
import SkeletonList from '@/components/SkeletonList.vue'
import ErrorState from '@/components/ErrorState.vue'

const route = useRoute()
const router = useRouter()
const app = useAppStore()

const kw = ref('')
const results = ref<Vod[]>([])
const searching = ref(false)
const searched = ref(false)
const searchError = ref('')
const keywords = ref<string[]>([])
const hotKeywords = ref<string[]>([])
const siteInfo = ref('')
const sugg = ref<string[]>([])
const suggLoading = ref(false)
// 结果视图：默认按影片聚合（同一部片只出现一次，可切换来源），
// 也保留原来的按站源分组，方便用户按熟悉的源浏览。
const viewMode = ref<'title' | 'site'>('title')
const sourceOpen = ref(false)
const sourcePick = ref<{ name: string; items: Vod[] } | null>(null)
// 最近一次真正发起搜索的词，避免 route.query 变化时重复搜同一个词
let lastSearched = ''
let seenKeys = new Set<string>()

onMounted(async () => {
  keywords.value = await api.keywords()
  // 热门词（feed 提取），失败静默
  api.hotKeywords().then(h => { hotKeywords.value = h }).catch(() => {})
  // 支持 ?kw=片子名 直接开搜。
  // 「继续观看」里源站已失效的记录会跳到这里（见 HomeView.openHistory），
  // 原先本页不读 query，跳过来是个空搜索页，用户还得自己再输一遍片名。
  const fromQuery = String(route.query.kw || '').trim()
  if (fromQuery) {
    kw.value = fromQuery
    await doSearch(fromQuery)
  }
})

// 已经打开搜索页时，再次带 kw 跳进来（比如又点了一条失效记录）也要生效。
// 只靠 onMounted 的话组件被复用，query 变了却不会重新搜。
watch(
  () => route.query.kw,
  (v) => {
    const w = String(v || '').trim()
    if (w && w !== lastSearched) {
      kw.value = w
      doSearch(w)
    }
  }
)

// 判断关键词是否为纯 ASCII（可能是拼音缩写）
const isPinyin = computed(() => {
  const w = kw.value.trim()
  return w.length > 0 && /^[a-zA-Z0-9]+$/.test(w)
})

// 按站源分组结果（“按站源”视图）
const grouped = computed(() => {
  const map = new Map<string, Vod[]>()
  for (const v of results.value) {
    const key = v.siteName || '其他'
    if (!map.has(key)) map.set(key, [])
    map.get(key)!.push(v)
  }
  return [...map.entries()]
})

// 按影片聚合：同名影片只出现一张卡，多个站源在弹层里切换。
// 标题归一化只去空白/标点，不合并不同年份的同名片，避免误合并。
function titleKey(name: string): string {
  // 只保留中文/英文/数字，去掉空白和标点；
  // 日文等其他标题归一化后可能为空，这时退回原字符串，避免被合并成同一部。
  const lower = (name || '').trim().toLowerCase()
  return lower.replace(/[^一-龥a-z0-9]/g, '') || lower
}

interface TitleGroup {
  key: string
  name: string
  items: Vod[]
}

const titleGroups = computed<TitleGroup[]>(() => {
  const map = new Map<string, TitleGroup>()
  for (const v of results.value) {
    const name = (v.name || '').trim()
    if (!name) continue
    const key = titleKey(name)
    let g = map.get(key)
    if (!g) {
      g = { key, name, items: [] }
      map.set(key, g)
    }
    g.items.push(v)
  }
  return [...map.values()]
})

function openTitleGroup(g: TitleGroup) {
  if (g.items.length === 1) {
    openSource(g.items[0])
    return
  }
  sourcePick.value = { name: g.name, items: g.items }
  sourceOpen.value = true
}

function openSource(v: Vod) {
  sourceOpen.value = false
  router.push({
    name: 'detail',
    query: { site: v.siteKey, siteName: v.siteName, id: v.id, name: v.name }
  })
}

// 搜索结果相关性排序（模糊匹配）
function rankResults(list: Vod[], word: string): Vod[] {
  const w = word.trim().toLowerCase()
  const score = (v: Vod): number => {
    const name = (v.name || '').toLowerCase()
    if (name === w) return 100          // 完全匹配
    if (name.startsWith(w)) return 80   // 前缀匹配
    if (name.includes(w)) return 60     // 包含匹配
    if (w.length >= 2 && name.replace(/[^\u4e00-\u9fa5a-z0-9]/g, '').includes(w.replace(/\s/g, ''))) return 40 // 去空格包含
    return 0                            // 不相关（保持原顺序）
  }
  // 稳定排序：按分数降序，分数相同保持原顺序
  return list
    .map((v, i) => ({ v, s: score(v), i }))
    .sort((a, b) => b.s - a.s || a.i - b.i)
    .map(x => x.v)
}

/** 流式结果按站源到达，依次合并；同一部片/同一个条目只保留一次。 */
function appendStreamResults(items: Vod[], word: string) {
  const ranked = rankResults(items, word)
  const added: Vod[] = []
  for (const v of ranked) {
    const key = `${v.siteKey || ''}|${v.id || v.name}`
    if (seenKeys.has(key)) continue
    seenKeys.add(key)
    added.push(v)
  }
  if (added.length) results.value.push(...added)
}

async function doSearch(k?: string) {
  const word = (k ?? kw.value).trim()
  if (!word) {
    app.showTip('请输入关键词')
    return
  }
  kw.value = word
  lastSearched = word
  // 把关键词写进 URL：从详情返回或刷新时还能恢复这次搜索。
  // 先同步 lastSearched，路由 watch 看到同一个词就不会重复搜。
  if (String(route.query.kw || '') !== word) {
    router.replace({ query: { ...route.query, kw: word } })
  }
  sugg.value = []
  results.value = []
  seenKeys = new Set<string>()
  siteInfo.value = ''
  searchError.value = ''
  searching.value = true
  searched.value = true
  // 取消上一次未完成的搜索，避免旧结果覆盖新结果
  if (searchAbort) searchAbort.abort()
  const ctrl = new AbortController()
  searchAbort = ctrl
  try {
    // 流式搜索：哪个站源先返回就先展示，不再等全部 18 个站源。
    await searchStream(word, {
      onMeta: (total) => {
        if (searchAbort !== ctrl) return
        siteInfo.value = total > 0 ? `正在搜索 0/${total} 个站源…` : '没有可用的搜索源'
      },
      onSite: (e) => {
        if (searchAbort !== ctrl) return
        appendStreamResults(e.items, word)
        siteInfo.value = `已完成 ${e.done}/${e.total} 个站源 · ${results.value.length} 条`
      },
      onSupplement: (items) => {
        if (searchAbort !== ctrl) return
        appendStreamResults(items, word)
      },
      onDone: (d) => {
        if (searchAbort !== ctrl) return
        siteInfo.value = `${d.sites}/${d.total} 个站源有响应 · ${results.value.length} 条`
      }
    }, ctrl.signal)
    if (searchAbort === ctrl) {
      // 搜索历史失败不影响结果展示
      api.pushKeyword(word).then((k) => { keywords.value = k }).catch(() => {})
    }
  } catch (e: any) {
    if (e?.name === 'AbortError') return
    const msg = humanizeApiError(e)
    if (!results.value.length) searchError.value = msg
    else app.showTip('部分站源搜索失败：' + msg)
  } finally {
    if (searchAbort === ctrl) {
      searchAbort = null
      searching.value = false
    }
  }
}

onUnmounted(() => {
  if (searchAbort) searchAbort.abort()
  if (suggAbort) suggAbort.abort()
})

function clearKw() {
  kw.value = ''
  results.value = []
  searched.value = false
  searchError.value = ''
  sugg.value = []
  sourceOpen.value = false
  sourcePick.value = null
  // 清空时把 URL 里的 kw 也去掉，避免刷新后又把旧词搜回来
  if (route.query.kw !== undefined) {
    const q = { ...route.query }
    delete q.kw
    router.replace({ query: q })
  }
}

function clearKeywords() {
  api.clearKeywords().then(() => {
    keywords.value = []
    app.showTip('已清空搜索记录')
  })
}

async function removeKeyword(k: string) {
  keywords.value = await api.removeKeyword(k)
}

// 实时联想 / 搜索竞态控制
let suggTimer = 0
let suggAbort: AbortController | null = null
let searchAbort: AbortController | null = null

function onInput() {
  const w = kw.value.trim()
  if (!w) {
    sugg.value = []
    return
  }
  if (suggTimer) clearTimeout(suggTimer)
  // abort 之前还未完成的联想请求，防止旧请求结果覆盖新输入的结果
  if (suggAbort) suggAbort.abort()
  suggTimer = window.setTimeout(async () => {
    const ctrl = new AbortController()
    suggAbort = ctrl
    try {
      sugg.value = await api.suggest(w, ctrl.signal)
    } catch (e: any) {
      if (e?.name !== 'AbortError') sugg.value = []
    } finally {
      if (suggAbort === ctrl) suggAbort = null
    }
  }, 350) // 350ms 防抖，减少打字过程中的无效请求
}
</script>

<template>
  <div class="page">
    <TopBar />
    <div class="search-box">
      <el-input
        v-model="kw"
        size="large"
        placeholder="输入片名，回车搜索（支持拼音首字母，如 sgyy → 三国演义）"
        clearable
        @keyup.enter="doSearch()"
        @input="onInput"
        @clear="clearKw"
      >
        <template #append>
          <el-button :loading="searching" @click="doSearch()">搜索</el-button>
        </template>
      </el-input>
      <!-- 拼音输入提示 -->
      <div v-if="isPinyin && !searched" class="pinyin-hint">
        检测到字母输入，将按「拼音首字母」匹配，如 sgyy → 三国演义
      </div>
    </div>

    <!-- 猜你想搜 -->
    <div v-if="sugg.length && !searched" class="sugg-box">
      <div class="kw-head">猜你想搜</div>
      <div class="sugg-chips">
        <span v-for="s in sugg" :key="s" class="chip" @click="doSearch(s)">{{ s }}</span>
      </div>
    </div>

    <div v-if="!searched && !sugg.length && keywords.length" class="kw-box">
      <div class="kw-head">
        <span>最近搜过</span>
        <span class="clear" @click="clearKeywords">清空记录</span>
      </div>
      <div class="kw-chips">
        <span v-for="k in keywords" :key="k" class="chip">
          <span class="chip-text" @click="doSearch(k)">{{ k }}</span>
          <span class="chip-del" title="删除" @click="removeKeyword(k)">✕</span>
        </span>
      </div>
    </div>

    <!-- 热门搜索 -->
    <div v-if="!searched && !sugg.length && hotKeywords.length" class="kw-box">
      <div class="kw-head"><span>热门搜索</span></div>
      <div class="kw-chips">
        <span v-for="k in hotKeywords" :key="k" class="chip hot" @click="doSearch(k)">{{ k }}</span>
      </div>
    </div>

    <div v-if="!searched && !sugg.length && !keywords.length && !hotKeywords.length" class="empty-guide">
      <div class="guide-title">搜索影片</div>
      <p class="guide-sub">会在已启用的协议型站源里并发检索（最多 18 个）</p>
      <p class="guide-sub">支持拼音首字母，如输入 sgyy 搜「三国演义」</p>
    </div>

    <div v-if="searched">
      <div class="section-title">
        搜索结果
        <span v-if="siteInfo" class="count">{{ siteInfo }}</span>
        <span v-if="results.length" class="count">
          {{ viewMode === 'title' ? `${titleGroups.length} 部 · ${results.length} 条` : `共 ${results.length} 条` }}
        </span>
        <span v-if="results.length" class="view-toggle">
          <span class="chip" :class="{ active: viewMode === 'title' }" @click="viewMode = 'title'">按影片</span>
          <span class="chip" :class="{ active: viewMode === 'site' }" @click="viewMode = 'site'">按站源</span>
        </span>
      </div>
      <!-- 还没有任何站源返回时才显示骨架；有结果就边收边展示 -->
      <SkeletonList v-if="searching && !results.length" type="card" :count="12" />
      <ErrorState
        v-else-if="searchError && !results.length"
        title="搜索失败"
        :message="searchError"
        @retry="doSearch()"
      />
      <!-- 搜索结果（流式返回，可能还在继续补） -->
      <div v-else-if="results.length">
        <p v-if="searchError" class="search-partial">
          部分站源未完成：{{ searchError }}（已展示已返回的结果）
        </p>
        <div v-if="viewMode === 'title'" class="agg-grid">
          <div
            v-for="g in titleGroups"
            :key="g.key"
            class="agg-card"
            role="button"
            tabindex="0"
            :aria-label="`${g.name}，${g.items.length} 个来源`"
            @click="openTitleGroup(g)"
            @keydown.enter="openTitleGroup(g)"
            @keydown.space.prevent="openTitleGroup(g)"
          >
            <div class="agg-poster">
              <span class="agg-ph" aria-hidden="true">{{ g.name.slice(0, 1) || '影' }}</span>
              <img v-if="g.items[0]?.pic" :src="imgUrl(g.items[0].pic)" :alt="g.name" loading="lazy" />
              <span v-if="g.items.length > 1" class="agg-badge">{{ g.items.length }} 个源</span>
            </div>
            <div class="agg-name">{{ g.name }}</div>
            <div class="agg-meta">
              {{ g.items.length > 1 ? '点击选择来源' : (g.items[0]?.siteName || '') }}
            </div>
          </div>
        </div>
        <div v-else>
          <div v-for="[site, vods] in grouped" :key="site" class="group">
            <div class="group-head">{{ site }} <span class="count">{{ vods.length }} 个结果</span></div>
            <VodGrid :vods="vods" />
          </div>
        </div>
      </div>
      <div v-else-if="!searching" class="empty">
        没有搜到结果，可以换个关键词，或到「设置 → 站源」检查源是否可用。
      </div>

      <!-- 多来源选择：同一部片在多个站源命中时，让用户挑一个播放 -->
      <el-dialog
        v-model="sourceOpen"
        :title="sourcePick ? `选择来源 · ${sourcePick.name}` : '选择来源'"
        width="min(520px, 92vw)"
        append-to-body
      >
        <div class="src-pick">
          <button
            v-for="v in sourcePick?.items || []"
            :key="v.siteKey + v.id"
            class="src-pick-row"
            @click="openSource(v)"
          >
            <span class="src-pick-main">
              <span class="src-pick-name">{{ v.siteName || '未知站源' }}</span>
              <span class="src-pick-meta">
                {{ [v.year, v.remark].filter(Boolean).join(' · ') || '点击进入详情' }}
              </span>
            </span>
            <span class="src-pick-arrow">›</span>
          </button>
        </div>
      </el-dialog>
    </div>
  </div>
</template>

<style scoped>
.search-box {
  padding: 16px 24px;
  max-width: 640px;
}
.pinyin-hint {
  margin-top: 6px;
  font-size: 12px;
  color: var(--primary, #409eff);
}
.sugg-box,
.kw-box {
  padding: 0 24px 16px;
}
.kw-head {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 10px;
  font-size: 14px;
  color: var(--sub);
}
.clear {
  color: var(--dim);
  cursor: pointer;
}
.sugg-chips,
.kw-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.chip {
  gap: 6px;
}
.chip.hot {
  color: var(--selected);
  border: 1px solid var(--selected);
  background: transparent;
}
.chip-text {
  cursor: pointer;
}
.chip-del {
  font-size: 10px;
  color: var(--dim);
  cursor: pointer;
  padding: 2px;
  border-radius: 50%;
}
.chip-del:hover {
  color: #ff4d4f;
  background: rgba(255, 77, 79, 0.15);
}
.view-toggle {
  margin-left: auto;
  display: flex;
  gap: 6px;
}
.view-toggle .chip {
  padding: 4px 10px;
  font-size: 12px;
}

/* 按影片聚合 */
.agg-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
  gap: 16px;
  padding: 0 24px;
}
.agg-card {
  cursor: pointer;
  outline: none;
}
.agg-poster {
  position: relative;
  aspect-ratio: 2 / 3;
  border-radius: var(--radius);
  overflow: hidden;
  background: var(--card);
  border: 2px solid transparent;
  transition: border-color 0.14s;
}
.agg-card:hover .agg-poster,
.agg-card:focus-visible .agg-poster {
  border-color: var(--txt);
}
.agg-ph {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 40px;
  font-weight: 700;
  color: var(--dim);
  background: linear-gradient(160deg, var(--surface-2) 0%, var(--surface) 100%);
}
.agg-poster img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.agg-badge {
  position: absolute;
  top: 6px;
  right: 6px;
  padding: 2px 7px;
  border-radius: 999px;
  background: rgba(0, 0, 0, 0.72);
  color: #fff;
  font-size: 11px;
  font-weight: 600;
  backdrop-filter: blur(4px);
}
.agg-name {
  margin-top: 8px;
  font-size: 14px;
  line-height: 1.3;
  color: var(--txt);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.agg-meta {
  margin-top: 2px;
  font-size: 12px;
  color: var(--dim);
}

/* 来源选择弹层 */
.src-pick {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.src-pick-row {
  display: flex;
  align-items: center;
  width: 100%;
  gap: 12px;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--card);
  color: var(--txt);
  text-align: left;
  cursor: pointer;
}
.src-pick-row:hover {
  border-color: var(--selected);
  background: var(--card-hi);
}
.src-pick-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.src-pick-name {
  font-size: 15px;
  font-weight: 600;
}
.src-pick-meta {
  font-size: 12px;
  color: var(--dim);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.src-pick-arrow {
  color: var(--dim);
  font-size: 20px;
}

.group {
  margin-bottom: 20px;
}
.group-head {
  font-size: 15px;
  font-weight: 600;
  color: var(--sub);
  padding: 0 24px;
  margin-bottom: 10px;
}
.group-head .count {
  font-size: 12px;
  color: var(--dim);
  font-weight: 400;
}
.empty {
  text-align: center;
  padding: 60px 24px;
  color: var(--dim);
}
.search-partial {
  margin: 0 24px 12px;
  padding: 8px 12px;
  border: 1px solid var(--warn);
  border-radius: var(--radius);
  color: var(--warn);
  font-size: 13px;
  line-height: 1.5;
}
.empty-guide {
  text-align: center;
  padding: 60px 24px;
}
.guide-title {
  font-size: 22px;
  font-weight: 600;
  margin-bottom: 10px;
}
.guide-sub {
  font-size: 13px;
  color: var(--dim);
  margin: 4px 0;
}

/* ===== 移动端响应式 ===== */
@media (max-width: 640px) {
  .top { padding: 8px 16px; gap: 8px; }
  .hints { padding: 0 16px; }
  .hint-item { font-size: 13px; padding: 8px 10px; }
  .groups { padding: 0 16px; }
  .group-head { font-size: 16px; padding: 12px 0 6px; }
  .result-list { padding: 0 16px; }
  .result-row { padding: 8px 0; gap: 10px; }
  .result-thumb { width: 80px; flex-shrink: 0; }
  .result-info .name { font-size: 14px; }
  .result-info .meta { font-size: 12px; }
  .empty-guide { padding: 40px 16px; }
  .guide-title { font-size: 18px; }
  .view-toggle { width: 100%; margin: 6px 16px 0; }
  .agg-grid {
    grid-template-columns: repeat(2, 1fr);
    gap: 10px;
    padding: 0 12px;
  }
  .agg-name { font-size: 13px; }
}
</style>
