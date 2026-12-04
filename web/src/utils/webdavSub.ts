// WebDAV 同目录字幕匹配：浏览页和播放页切集共用。
import type { WebdavEntry } from '@/types'

const SUB_EXTS = ['.srt', '.vtt', '.ass', '.ssa']

function decodeName(s: string): string {
  try { return decodeURIComponent(s) } catch { return s }
}

export function baseOf(nameOrUrl: string): string {
  const n = decodeName(nameOrUrl.split('/').pop() || '')
  const dot = n.lastIndexOf('.')
  return (dot > 0 ? n.slice(0, dot) : n).trim().toLowerCase()
}

function subScore(name: string): number {
  const n = decodeName(name).toLowerCase()
  let s = 0
  if (/chs|zh|中文|简体|中字/.test(n)) s += 4
  if (/cht|繁体|繁體/.test(n)) s += 2
  if (/eng|english|英文/.test(n)) s += 1
  return s
}

/** 在目录项里找与视频同名的字幕，优先中文轨。 */
export function findSidecarSub(entries: WebdavEntry[], videoUrl: string): WebdavEntry | null {
  const base = baseOf(videoUrl)
  if (!base) return null
  const candidates = entries
    .filter((e) => {
      if (e.isDir) return false
      const dot = e.name.lastIndexOf('.')
      return dot > 0 && SUB_EXTS.includes(e.name.slice(dot).toLowerCase())
    })
    .filter((e) => {
      const sb = baseOf(e.name)
      return sb === base || sb.startsWith(base + '.') || sb.startsWith(base + '_') || sb.startsWith(base + '-')
    })
    .sort((a, b) => subScore(b.name) - subScore(a.name))
  return candidates[0] || null
}

/** 从视频 url/href 推出所在目录。 */
export function dirOf(url: string): string {
  return url.replace(/[?#].*$/, '').replace(/\/[^/]*$/, '')
}
