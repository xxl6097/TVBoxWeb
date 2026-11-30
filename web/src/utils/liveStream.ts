/**
 * 直播地址相关的工具，与鸿蒙版 `common/Live.ets`、`common/StreamTag.ets` 对齐。
 *
 * 两件事：
 *  1. normalizeLiveUrl —— 修掉路径里的重复斜杠（带鉴权的源上 // 会直接 403）；
 *  2. 干净上游优先 —— 咪咕等转发会在画面右上角烧水印，央视频官方 CDN 是干净的，
 *     同频道多线路时把干净的排前面；干净源一旦失败进 5 分钟冷却，别每次都黑屏一下。
 */

const CLEAN_HINTS = [
  'ysp.cctv.cn', // 央视频官方 CDN（CCTV 自己家的流）
  '/relay/ysp', // iFan 把央视频转发成本地路径
  '/ysp/'
]

const CLEAN_COOLDOWN_MS = 5 * 60 * 1000

let cleanCooldownUntil = 0

/**
 * 修掉协议之后、查询串之前的重复斜杠。
 *
 * 带鉴权的直播源对路径很敏感：`...:88//uuxia/relay/x.m3u8` 会被服务端当成
 * 另一条路径，直接回 403「身份认证失败」。很多 m3u 生成端会把 base 和 path
 * 各带一个 `/` 拼成双斜杠。只动路径段 —— query 里的 `//` 可能是被嵌套的
 * 另一个 URL，改了会坏。
 */
export function normalizeLiveUrl(u: string): string {
  if (!u) return u
  const qi = u.indexOf('?')
  const base = qi >= 0 ? u.slice(0, qi) : u
  const query = qi >= 0 ? u.slice(qi) : ''
  const s = base.indexOf('://')
  if (s < 0) return u
  const scheme = base.slice(0, s + 3)
  const rest = base.slice(s + 3).replace(/\/{2,}/g, '/')
  return scheme + rest + query
}

/** 只看 URL 特征，不管冷却状态 */
export function hasCleanHint(url: string): boolean {
  if (!url) return false
  const u = url.toLowerCase()
  return CLEAN_HINTS.some((h) => u.includes(h))
}

/** 这条地址现在值不值得优先选：本身干净，且干净上游没在冷却 */
export function isCleanStream(url: string): boolean {
  if (Date.now() < cleanCooldownUntil) return false
  return hasCleanHint(url)
}

/** 干净上游刚失败：进入冷却，这段时间不再优先它 */
export function markCleanFail(): void {
  cleanCooldownUntil = Date.now() + CLEAN_COOLDOWN_MS
}

/**
 * 排一个频道所有可用线路的播放顺序。
 *
 * 顺序：规范化去重 → 干净上游在前 → 本机播放失败过的排到最后。
 * 只在确实存在不同类别的线路时才重排，否则保持源里的原顺序（不认识的源不瞎动）。
 */
export function orderLiveUrls(urls: string[], failed: Set<string> = new Set()): string[] {
  const seen = new Set<string>()
  const list: string[] = []
  for (const raw of urls) {
    const u = normalizeLiveUrl((raw || '').trim())
    if (!u || seen.has(u)) continue
    seen.add(u)
    list.push(u)
  }
  if (list.length < 2) return list

  const clean = list.filter((u) => isCleanStream(u))
  const other = list.filter((u) => !isCleanStream(u))
  const ordered = clean.length > 0 && other.length > 0 ? clean.concat(other) : list.slice()

  const ok = ordered.filter((u) => !failed.has(u))
  const bad = ordered.filter((u) => failed.has(u))
  return bad.length > 0 && ok.length > 0 ? ok.concat(bad) : ordered
}
