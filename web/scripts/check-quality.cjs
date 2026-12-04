// 画质/弱网自适应回归检查。
const { readFileSync } = require('fs')
const path = require('path')

const ROOT = path.resolve(__dirname, '..')
const read = (p) => readFileSync(path.join(ROOT, p), 'utf8')

let pass = 0
let fail = 0
function check(ok, name) {
  if (ok) { pass++; console.log('  ✓ ' + name) }
  else { fail++; console.log('  ✗ ' + name) }
}

const q = read('src/utils/quality.ts')
check(/export const SMOOTH = 481/.test(q), '存在「流畅」模式哨兵')
const panel = read('src/components/player/PlayerSettingsPanel.vue')
check((panel.match(/流畅/g) || []).length >= 2, '桌面/移动面板都有「流畅」档')
check(/单文件 \/ 单清晰度/.test(panel), '单文件源会说明无法切画质')
const player = read('src/views/PlayerView.vue')
check(/function armStallDowngrade/.test(player), '有卡顿降档逻辑')
check(/hls\.nextLevel = cur - 1/.test(player), '自动模式卡顿时降一档')
check(/hls\.currentLevel = Math\.max\(0, cur - 1\)/.test(player), '流畅模式卡顿时继续降档')
check(/6\d{3}|}, 6000\)/.test(player), '只在持续卡顿后降档，避免误判')
check(/网络较慢，可在播放设置切到「流畅」/.test(player), '手动锁定画质时只提示不擅自降档')

console.log(`\n${fail === 0 ? '全部通过' : fail + ' 项失败'}（${pass} 通过）`)
process.exit(fail === 0 ? 0 : 1)
