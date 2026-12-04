// 大屏 / 电视遥控器空间导航。
//
// 浏览器的默认 Tab 顺序在电视遥控器上不可用：遥控器只有方向键 + OK + 返回。
// 这里按元素在屏幕上的几何位置计算「往哪个方向走」，把焦点移动过去。
// 只在用户主动开启「大屏遥控模式」后生效，避免影响普通桌面用户。
import { ref } from 'vue'
import router from '@/router'

const TV_MODE_KEY = 'yz_tv_mode'

export const tvModeEnabled = ref(false)
let attached = false

function readInitial(): boolean {
  try {
    const search = new URLSearchParams(location.search)
    if (search.get('tv') === '1') return true
    if (search.get('tv') === '0') return false
    const hashQuery = location.hash.includes('?') ? location.hash.split('?')[1] : ''
    if (hashQuery) {
      const hq = new URLSearchParams(hashQuery)
      if (hq.get('tv') === '1') return true
      if (hq.get('tv') === '0') return false
    }
    return localStorage.getItem(TV_MODE_KEY) === '1'
  } catch {
    return false
  }
}

function applyBodyClass(on: boolean) {
  document.body.classList.toggle('tv-mode', on)
}

const CANDIDATE_SELECTOR = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
  '[role="button"]:not([aria-disabled="true"])'
].join(',')

function isTypingTarget(el: Element | null): boolean {
  if (!el) return false
  const tag = el.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || (el as HTMLElement).isContentEditable
}

/** 有弹层时只在最上层弹层里导航，避免焦点跑到被遮住的页面上。 */
function navRoot(): ParentNode {
  const overlays = Array.from(document.querySelectorAll<HTMLElement>('.el-overlay'))
    .filter((el) => {
      const style = getComputedStyle(el)
      return style.display !== 'none' && style.visibility !== 'hidden' && el.getClientRects().length > 0
    })
  return overlays.length ? overlays[overlays.length - 1] : document
}

function focusables(root: ParentNode): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(CANDIDATE_SELECTOR)).filter((el) => {
    if (el.getAttribute('aria-hidden') === 'true') return false
    const rect = el.getBoundingClientRect()
    if (rect.width < 2 || rect.height < 2) return false
    const style = getComputedStyle(el)
    return style.visibility !== 'hidden' && style.display !== 'none'
  })
}

function center(rect: DOMRect): { x: number; y: number } {
  return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 }
}

function moveFocus(dir: 'up' | 'down' | 'left' | 'right'): boolean {
  const root = navRoot()
  const list = focusables(root)
  if (!list.length) return false
  const active = document.activeElement as HTMLElement | null
  const current = active && active !== document.body && list.includes(active) ? active : null
  if (!current) {
    list[0].focus()
    list[0].scrollIntoView({ block: 'nearest', inline: 'nearest' })
    return true
  }
  const from = center(current.getBoundingClientRect())
  let best: HTMLElement | null = null
  let bestScore = Infinity
  for (const el of list) {
    if (el === current) continue
    const rect = el.getBoundingClientRect()
    const to = center(rect)
    const dx = to.x - from.x
    const dy = to.y - from.y
    let primary = 0
    let secondary = 0
    if (dir === 'right' && dx > 4) { primary = dx; secondary = Math.abs(dy) }
    else if (dir === 'left' && dx < -4) { primary = -dx; secondary = Math.abs(dy) }
    else if (dir === 'down' && dy > 4) { primary = dy; secondary = Math.abs(dx) }
    else if (dir === 'up' && dy < -4) { primary = -dy; secondary = Math.abs(dx) }
    else continue
    // 同列/同行优先：横向移动更看重纵向对齐，纵向移动更看重横向对齐
    const score = primary + secondary * 0.55
    if (score < bestScore) {
      bestScore = score
      best = el
    }
  }
  if (!best) return false
  best.focus()
  best.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  return true
}

function onKeydown(e: KeyboardEvent) {
  if (!tvModeEnabled.value) return
  if (e.ctrlKey || e.metaKey || e.altKey) return
  if (isTypingTarget(e.target as Element | null)) return
  const name = String(router.currentRoute.value.name || '')
  // 播放页/直播页有自己的方向键语义（快进/音量/换台），不要抢
  if (name === 'play' || name === 'live') return
  const root = navRoot()
  const overlayOpen = root !== document

  if (e.key === 'ArrowUp' || e.key === 'ArrowDown' || e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
    const dir = e.key === 'ArrowUp' ? 'up' : e.key === 'ArrowDown' ? 'down' : e.key === 'ArrowLeft' ? 'left' : 'right'
    if (moveFocus(dir)) e.preventDefault()
    return
  }
  // 返回键 / Esc：弹层打开时交给弹层自己处理
  if (['Escape', 'Backspace', 'BrowserBack', 'GoBack', 'XF86Back'].includes(e.key) && !overlayOpen) {
    e.preventDefault()
    const back = (window.history.state as { back?: string } | null)?.back
    if (typeof back === 'string' && back.length > 0) router.back()
    else router.replace('/')
  }
}

export function setTvMode(on: boolean) {
  tvModeEnabled.value = on
  try { localStorage.setItem(TV_MODE_KEY, on ? '1' : '0') } catch { /* ignore */ }
  applyBodyClass(on)
  if (on) attach()
  else detach()
}

function attach() {
  if (attached) return
  window.addEventListener('keydown', onKeydown)
  attached = true
}

function detach() {
  if (!attached) return
  window.removeEventListener('keydown', onKeydown)
  attached = false
}

/** 应用启动时调用一次；返回清理函数。 */
export function initSpatialNav() {
  const on = readInitial()
  tvModeEnabled.value = on
  applyBodyClass(on)
  if (on) attach()
  return () => detach()
}
