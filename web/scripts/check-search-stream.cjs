// 流式搜索回归检查：后端 NDJSON + 前端边收边展示。
const { readFileSync } = require('fs')
const path = require('path')

const ROOT = path.resolve(__dirname, '..')
const read = (p) => readFileSync(path.join(ROOT, p), 'utf8')

let pass = 0
let fail = 0
function check(ok, name) {
  if (ok) {
    pass++
    console.log('  ✓ ' + name)
  } else {
    fail++
    console.log('  ✗ ' + name)
  }
}

console.log('[后端]')
const apiGo = read('../internal/api/api.go')
check(/\/api\/search\/stream/.test(apiGo), '注册了 /api/search/stream')
check(/func hSearchStream/.test(apiGo), '存在流式搜索 handler')
check(/application\/x-ndjson/.test(apiGo), '返回 NDJSON')
check(/flusher\.Flush/.test(apiGo) && /X-Accel-Buffering/.test(apiGo), '逐条 flush 且提示代理不缓冲')
check(/type.*site/.test(apiGo) && /"type": "done"/.test(apiGo), '包含 site/done 事件')

console.log('\n[前端]')
const apiTs = read('src/api.ts')
check(/export async function searchStream/.test(apiTs), 'api.ts 提供 searchStream')
check(/getReader\(\)/.test(apiTs) && /indexOf\('\\n'\)/.test(apiTs), '按行解析 ReadableStream')
check(/onSite/.test(apiTs) && /onDone/.test(apiTs), '暴露逐站/完成回调')

const view = read('src/views/SearchView.vue')
check(/searchStream\(word/.test(view), '搜索页使用流式接口')
check(/results\.value\.push/.test(view), '每收到一个站源就追加结果')
check(/searching && !results\.length/.test(view), '只有完全没结果时才显示骨架屏')
check(/onDone/.test(view), '完成后更新站源统计')

const sw = read('public/sw.js')
check(/startsWith\('\/api\/search\/stream'\)/.test(sw), 'Service Worker 不缓存搜索流')
check(/yzz-v3/.test(sw), 'SW 版本已升级')

console.log(`\n${fail === 0 ? '全部通过' : fail + ' 项失败'}（${pass} 通过）`)
process.exit(fail === 0 ? 0 : 1)
