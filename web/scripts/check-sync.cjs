// 播放历史/收藏 WebDAV 同步回归检查。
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

const apiGo = read('../internal/api/api.go')
check(/\/api\/sync\/upload/.test(apiGo) && /\/api\/sync\/download/.test(apiGo), '注册上传/下载接口')
check(/func hSyncUpload/.test(apiGo) && /func hSyncDownload/.test(apiGo), '存在同步 handlers')
const worker = read('../internal/api/sync_worker.go')
check(/webdav\.PutCtx/.test(worker) && /webdav\.GetCtx/.test(worker), '通过 WebDAV 读写')
check(/func StartSyncWorker/.test(worker) && /func autoSyncOnce/.test(worker), '后台自动同步 worker')
check(/syncPayloadHash/.test(worker), '按内容哈希避免重复上传')
check(/\/api\/sync\/config/.test(apiGo), '同步配置接口')

const wd = read('../internal/webdav/webdav.go')
check(/func PutCtx/.test(wd) && /func GetCtx/.test(wd), 'WebDAV PUT/GET 实现')
check(/func SyncURL/.test(wd), '同步路径拼接')

const st = read('../internal/store/store.go')
check(/type SyncData/.test(st) && /func SyncSnapshot/.test(st) && /func MergeSync/.test(st), 'store 提供快照与合并')
check(/HistoryUpdated/.test(st) && /FavoritesAdded/.test(st), '合并结果包含新增/更新统计')

const apiTs = read('src/api.ts')
check(/syncUpload:/.test(apiTs) && /syncDownload:/.test(apiTs), '前端 API 方法')

const settings = read('src/views/SettingsView.vue')
check(/云端同步/.test(settings), '设置页有云端同步入口')
check(/上传到云端/.test(settings) && /从云端合并/.test(settings), '上传/合并按钮')
check(/自动上传/.test(settings) && /启动时自动合并/.test(settings), '自动同步开关')
check(/syncInterval/.test(settings) && /自动上传间隔/.test(settings), '自动上传间隔')
check(/merge.*只增不删|只增不删/.test(settings), '说明合并策略')

console.log(`\n${fail === 0 ? '全部通过' : fail + ' 项失败'}（${pass} 通过）`)
process.exit(fail === 0 ? 0 : 1)
