/**
 * 网页全屏（Fullscreen API）的兼容封装。
 *
 * 直播页本身已经铺满视口（`position: fixed; inset: 0`），但浏览器地址栏、
 * 标签页还在，手机上的地址栏也会占掉一截。要真正「全屏看直播」得调原生
 * Fullscreen API，把浏览器自己的 UI 也收起来。
 *
 * 兼容点：
 * - Chrome / Edge / Firefox / Safari 桌面：标准 API；
 * - 旧 Safari：webkitRequestFullscreen / webkitExitFullscreen；
 * - 旧 Firefox：mozRequestFullScreen / mozCancelFullScreen；
 * - iOS Safari（iPhone）：普通元素**没有** Fullscreen API（只有 <video> 的
 *   原生全屏，那会盖掉抽屉/HUD），这里返回 'unsupported'，由调用方提示
 *   「添加到主屏幕」。
 */

const FS_EVENTS = [
  'fullscreenchange',
  'webkitfullscreenchange',
  'mozfullscreenchange',
  'MSFullscreenChange'
]

type AnyDoc = Document & {
  webkitFullscreenElement?: Element | null
  mozFullScreenElement?: Element | null
  msFullscreenElement?: Element | null
  webkitExitFullscreen?: () => void
  mozCancelFullScreen?: () => void
  msExitFullscreen?: () => void
}

type AnyEl = HTMLElement & {
  webkitRequestFullscreen?: (options?: unknown) => Promise<void> | void
  mozRequestFullScreen?: () => Promise<void> | void
  msRequestFullscreen?: () => Promise<void> | void
}

function doc(): AnyDoc | null {
  return typeof document === 'undefined' ? null : (document as AnyDoc)
}

/** 当前是否处于全屏（兼容各内核的前缀属性） */
export function isFullscreen(): boolean {
  const d = doc()
  if (!d) return false
  return !!(
    d.fullscreenElement ||
    d.webkitFullscreenElement ||
    d.mozFullScreenElement ||
    d.msFullscreenElement
  )
}

/** 这个元素能不能走原生全屏 */
export function fullscreenSupported(el: Element | null | undefined): boolean {
  if (!el) return false
  const e = el as AnyEl
  return !!(
    e.requestFullscreen ||
    e.webkitRequestFullscreen ||
    e.mozRequestFullScreen ||
    e.msRequestFullscreen
  )
}

/** 退出全屏。返回是否成功发出退出请求（已经不在全屏时也算成功）。 */
export async function exitFullscreen(): Promise<boolean> {
  const d = doc()
  if (!d) return false
  if (!isFullscreen()) return true
  try {
    if (d.exitFullscreen) await d.exitFullscreen()
    else if (d.webkitExitFullscreen) d.webkitExitFullscreen()
    else if (d.mozCancelFullScreen) d.mozCancelFullScreen()
    else if (d.msExitFullscreen) d.msExitFullscreen()
    return true
  } catch {
    return false
  }
}

export type FullscreenResult = 'on' | 'off' | 'unsupported' | 'failed'

/**
 * 切换全屏。调用方拿到 'unsupported' / 'failed' 时给一句人话提示，
 * 不要静默失败（用户会以为按钮坏了）。
 */
export async function toggleFullscreen(el: Element | null | undefined): Promise<FullscreenResult> {
  if (typeof document === 'undefined') return 'unsupported'
  if (isFullscreen()) {
    return (await exitFullscreen()) ? 'off' : 'failed'
  }
  if (!el) return 'failed'
  const e = el as AnyEl
  const req =
    e.requestFullscreen ||
    e.webkitRequestFullscreen ||
    e.mozRequestFullScreen ||
    e.msRequestFullscreen
  if (!req) return 'unsupported'
  try {
    let p: Promise<void> | void
    if (e.requestFullscreen) {
      // navigationUI: 'hide' 让 Chrome 收起它自己的全屏提示条
      p = e.requestFullscreen({ navigationUI: 'hide' })
    } else {
      p = req.call(el)
    }
    if (p && typeof (p as Promise<void>).then === 'function') await p
    return 'on'
  } catch {
    // 个别内核不接受 options（或用户拒绝），不带参数再试一次
    try {
      const p2 = req.call(el)
      if (p2 && typeof (p2 as Promise<void>).then === 'function') await p2
      return 'on'
    } catch {
      return 'failed'
    }
  }
}

/**
 * 订阅全屏状态变化。返回取消订阅函数。
 *
 * 四个前缀事件都监听：Safari 只发 webkitfullscreenchange，Firefox 旧版发
 * mozfullscreenchange；只监听标准事件的话，用 Esc / 手势退出全屏后按钮图标
 * 不会跟着变。
 */
export function onFullscreenChange(fn: () => void): () => void {
  if (typeof document === 'undefined') return () => {}
  for (const ev of FS_EVENTS) document.addEventListener(ev, fn)
  return () => {
    for (const ev of FS_EVENTS) document.removeEventListener(ev, fn)
  }
}

/** 全屏时尽量锁横屏（手机上看 16:9 直播更合适），不支持就忽略 */
export function tryLockLandscape(): void {
  if (typeof screen === 'undefined') return
  const coarse =
    typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches
  if (!coarse) return
  try {
    const p = (screen as any)?.orientation?.lock?.('landscape')
    if (p && typeof p.catch === 'function') p.catch(() => {})
  } catch {
    /* 桌面 / iOS 不支持，忽略 */
  }
}

/** 退出全屏后解除方向锁定 */
export function tryUnlockOrientation(): void {
  if (typeof screen === 'undefined') return
  try {
    ;(screen as any)?.orientation?.unlock?.()
  } catch {
    /* ignore */
  }
}
