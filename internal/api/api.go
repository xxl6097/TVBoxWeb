// Package api 实现 REST API 与视频流代理。
package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xxl6097/TVBoxWeb/internal/cms"
	"github.com/xxl6097/TVBoxWeb/internal/crawler"
	"github.com/xxl6097/TVBoxWeb/internal/httpc"
	"github.com/xxl6097/TVBoxWeb/internal/live"
	"github.com/xxl6097/TVBoxWeb/internal/liveprobe"
	"github.com/xxl6097/TVBoxWeb/internal/metrics"
	"github.com/xxl6097/TVBoxWeb/internal/model"
	"github.com/xxl6097/TVBoxWeb/internal/netguard"
	"github.com/xxl6097/TVBoxWeb/internal/pinyin"
	"github.com/xxl6097/TVBoxWeb/internal/quality"
	"github.com/xxl6097/TVBoxWeb/internal/resolve"
	"github.com/xxl6097/TVBoxWeb/internal/store"
	"github.com/xxl6097/TVBoxWeb/internal/upgrade"
	"github.com/xxl6097/TVBoxWeb/internal/webdav"
)

// 版本信息（通过 ldflags -X 注入，默认值兜底）。
var (
	AppVersion = "v1.14.5"
	BuildTime  = "unknown"
)

// upgrader 升级器实例（如果启用）
var upgrader upgrade.Upgrader

// restarter 重启器实例（如果启用）
var restarter upgrade.Restarter

// 升级相关类型别名
type (
	UpgradeProgress = upgrade.UpgradeProgress
	UpgradeStage    = upgrade.UpgradeStage
)

// 升级阶段常量
const (
	StageChecking    = upgrade.StageChecking
	StageDownloading = upgrade.StageDownloading
	StageVerifying   = upgrade.StageVerifying
	StageReplacing   = upgrade.StageReplacing
	StageDone        = upgrade.StageDone
)

// startTime 服务启动时间，用于健康检查返回 uptime。
var startTime time.Time

// wsHub 全局 WebSocket Hub 引用（由 main 设置）。
var wsHub interface{}

// SetStartTime 由 main 包设置服务启动时间。
func SetStartTime(t time.Time) {
	startTime = t
}

// SetWSHub 由 main 包设置全局 WebSocket Hub。
func SetWSHub(hub interface{}) {
	wsHub = hub
	// 初始化 store 包的 Hub 访问器
	store.InitWSHub(func() interface{} { return wsHub })
	// 注入 metrics 的 WebSocket 连接数获取器
	if h, ok := hub.(interface{ Size() int }); ok {
		metrics.SetWSConnectionGetter(func() int { return h.Size() })
	}
}

// SetUpgrader 设置升级器（由 main 包调用）
func SetUpgrader(u upgrade.Upgrader) {
	upgrader = u
}

// SetRestarter 设置重启器（由 main 包调用）
func SetRestarter(r upgrade.Restarter) {
	restarter = r
}

// Handler 返回根路由。
func Handler() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", hHealth)
	// 登录（账号密码由上层库通过 tvbox.WithLogin 注入）
	mux.HandleFunc("/api/session", hSession)
	mux.HandleFunc("/api/login", hLogin)
	mux.HandleFunc("/api/logout", hLogout)
	mux.HandleFunc("/api/status", hStatus)
	mux.HandleFunc("/api/metrics", hMetrics)
	mux.HandleFunc("/api/version", hVersion)
	mux.HandleFunc("/api/upgrade/check", hUpgradeCheck)
	mux.HandleFunc("/api/upgrade/run", hUpgradeRun)
	mux.HandleFunc("/api/restart", hRestart)
	mux.HandleFunc("/api/sites", hSites)
	mux.HandleFunc("/api/sites/enabled", hSitesEnabled)
	mux.HandleFunc("/api/sites/speed", hSitesSpeed)
	mux.HandleFunc("/api/sites/health", hSitesHealth)
	mux.HandleFunc("/api/config", hConfig)
	mux.HandleFunc("/api/subscription", hSubscription)
	mux.HandleFunc("/api/categories", hCategories)
	mux.HandleFunc("/api/vod", hVod)
	mux.HandleFunc("/api/vod/detail", hVodDetail)
	mux.HandleFunc("/api/search", hSearch)
	mux.HandleFunc("/api/search/stream", hSearchStream)
	mux.HandleFunc("/api/suggest", hSuggest)
	mux.HandleFunc("/api/resolve", hResolve)
	mux.HandleFunc("/api/pinyin/abbr", hPinyinAbbr)

	mux.HandleFunc("/api/history", hHistory)
	mux.HandleFunc("/api/history/pos", hHistoryPos)
	mux.HandleFunc("/api/history/remove", hHistoryRemove)
	mux.HandleFunc("/api/history/clear", hHistoryClear)
	mux.HandleFunc("/api/favorites", hFavorites)
	mux.HandleFunc("/api/favorites/toggle", hFavToggle)
	mux.HandleFunc("/api/favorites/groups", hFavGroups)
	mux.HandleFunc("/api/favorites/group/create", hFavGroupCreate)
	mux.HandleFunc("/api/favorites/group/update", hFavGroupUpdate)
	mux.HandleFunc("/api/favorites/group/delete", hFavGroupDelete)
	mux.HandleFunc("/api/favorites/move", hFavMove)
	mux.HandleFunc("/api/favorites/batch/remove", hFavBatchRemove)
	mux.HandleFunc("/api/favorites/batch/move", hFavBatchMove)
	mux.HandleFunc("/api/favorites/import", hFavImport)
	mux.HandleFunc("/api/keywords", hKeywords)
	mux.HandleFunc("/api/keywords/remove", hKeywordRemove)
	mux.HandleFunc("/api/keywords/hot", hHotKeywords)

	mux.HandleFunc("/api/live/url", hLiveURL)
	mux.HandleFunc("/api/live/sources", hLiveSources)
	mux.HandleFunc("/api/live/channels", hLiveChannels)
	mux.HandleFunc("/api/live/favs", hLiveFavs)
	mux.HandleFunc("/api/live/epg", hLiveEpg)
	mux.HandleFunc("/api/live/epg/batch", hLiveEpgBatch)
	mux.HandleFunc("/api/live/fav/toggle", hLiveFavToggle)
	mux.HandleFunc("/api/live/rank/one", hLiveRankOne)
	mux.HandleFunc("/api/live/rank", hLiveRank)
	mux.HandleFunc("/api/live/probe/channels", hLiveProbeChannels)
	mux.HandleFunc("/api/peek", hPeek)

	mux.HandleFunc("/api/crawl", hCrawl)
	mux.HandleFunc("/api/feed", hFeed)
	mux.HandleFunc("/api/quality/master", hQualityMaster)
	mux.HandleFunc("/api/prefs", hPrefs)
	mux.HandleFunc("/api/prefs/skip", hPrefsSkip)

	mux.HandleFunc("/api/webdav/sources", hWdSources)
	mux.HandleFunc("/api/webdav/probe", hWdProbe)
	mux.HandleFunc("/api/webdav/list", hWdList)
	mux.HandleFunc("/api/webdav/scan", hWdScan)
	mux.HandleFunc("/api/webdav/vods", hWdVods)
	mux.HandleFunc("/api/webdav/history", hWdHistory)
	mux.HandleFunc("/api/webdav/history/update", hWdHistoryUpdate)
	mux.HandleFunc("/api/webdav/history/remove", hWdHistoryRemove)
	mux.HandleFunc("/api/webdav/history/clear", hWdHistoryClear)

	// 播放历史 / 收藏同步到用户自己的 WebDAV
	mux.HandleFunc("/api/sync/config", hSyncConfig)
	mux.HandleFunc("/api/sync/upload", hSyncUpload)
	mux.HandleFunc("/api/sync/download", hSyncDownload)

	mux.HandleFunc("/api/direct", hDirect)
	mux.HandleFunc("/api/privacy", hPrivacy)
	mux.HandleFunc("/api/backup", hBackup)
	mux.HandleFunc("/api/restore", hRestore)
	mux.HandleFunc("/api/reset", hReset)

	mux.HandleFunc("/api/proxy", hProxy)
	mux.HandleFunc("/api/img", hImg)
	// MKV 等浏览器不支持的容器：服务端实时转封装成 fMP4
	mux.HandleFunc("/api/remux", hRemux)
	// 用源 id 换播放所需的 Basic Auth（列表接口的密码是掩码，不能直接用）
	mux.HandleFunc("/api/webdav/auth", hWdAuth)
	return mux
}

// ---------- 工具 ----------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(normalize(v))
}

// writeJSONWithCache 带缓存控制的 JSON 响应。
// maxAge 单位秒，etag 可选（空字符串则不设置）。
func writeJSONWithCache(w http.ResponseWriter, code int, v any, maxAge int, etag string) {
	if etag != "" {
		w.Header().Set("ETag", `"`+etag+`"`)
	}
	if maxAge > 0 {
		w.Header().Set("Cache-Control", fmt.Sprintf("max-age=%d, must-revalidate", maxAge))
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(normalize(v))
}

// checkETag 检查请求的 If-None-Match，匹配则返回 304，返回 true 表示已响应。
func checkETag(w http.ResponseWriter, r *http.Request, etag string) bool {
	if etag == "" {
		return false
	}
	inm := r.Header.Get("If-None-Match")
	if inm == `"`+etag+`"` || inm == etag {
		w.WriteHeader(http.StatusNotModified)
		metrics.RecordCacheHit()
		return true
	}
	return false
}

// normalize 递归把 nil slice/map 转成空 slice/map，避免前端收到 null
// （前端模板普遍直接读 arr.length，null 会抛 TypeError 导致白屏）。
// depth 限制防止循环引用导致栈溢出。
func normalize(v any) any { return normalizeDepth(v, 0) }

func normalizeDepth(v any, depth int) any {
	if depth > 20 {
		return v // 超过深度限制，原样返回，防止循环引用
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return v
	}
	switch rv.Kind() {
	case reflect.Ptr, reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		return normalizeDepth(rv.Elem().Interface(), depth+1)
	case reflect.Slice:
		if rv.IsNil() {
			return reflect.MakeSlice(rv.Type(), 0, 0).Interface()
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			n := normalizeDepth(rv.Index(i).Interface(), depth+1)
			// normalizeDepth 对 nil 指针会返回 nil；这里必须先判 nil 再取
			// reflect.TypeOf —— 对 nil 调用 AssignableTo 会直接 panic。
			if n == nil {
				continue
			}
			nv := reflect.ValueOf(n)
			if nv.Type().AssignableTo(rv.Type().Elem()) {
				out.Index(i).Set(nv)
			}
		}
		return out.Interface()
	case reflect.Map:
		if rv.IsNil() {
			return reflect.MakeMap(rv.Type()).Interface()
		}
		out := reflect.MakeMap(rv.Type())
		iter := rv.MapRange()
		for iter.Next() {
			n := normalizeDepth(iter.Value().Interface(), depth+1)
			if n == nil {
				// 值为 nil 时保留原键（SetMapIndex 传零值会删键，语义就不对了）
				out.SetMapIndex(iter.Key(), iter.Value())
				continue
			}
			nv := reflect.ValueOf(n)
			if nv.Type().AssignableTo(rv.Type().Elem()) {
				out.SetMapIndex(iter.Key(), nv)
			} else {
				out.SetMapIndex(iter.Key(), iter.Value())
			}
		}
		return out.Interface()
	case reflect.Struct:
		out := reflect.New(rv.Type()).Elem()
		for i := 0; i < rv.NumField(); i++ {
			f := rv.Field(i)
			if f.CanInterface() {
				n := normalizeDepth(f.Interface(), depth+1)
				if n == nil {
					// 字段本身就是 nil（典型：EpgBrief.Now / .Next），保持零值
					continue
				}
				nv := reflect.ValueOf(n)
				if nv.Type().AssignableTo(rv.Type().Field(i).Type) {
					out.Field(i).Set(nv)
				} else {
					out.Field(i).Set(f)
				}
			}
		}
		return out.Interface()
	default:
		return v
	}
}

// ---------- 结构化错误码 ----------
// 前端 humanizeApiError() 据此给出可操作的中文建议，而不是只显示 HTTP 状态码。
const (
	ErrBadRequest = "ERR_BAD_REQUEST"
	ErrTimeout    = "ERR_TIMEOUT"
	ErrUpstream   = "ERR_UPSTREAM"
	ErrSite       = "ERR_SITE"
	ErrAuth       = "ERR_AUTH"
	ErrNotFound   = "ERR_NOT_FOUND"
	ErrNetwork    = "ERR_NETWORK"
	ErrInternal   = "ERR_INTERNAL"
)

// errCodeOf 根据 HTTP 状态与错误文案推断错误码，
// 这样所有现存 fail() 调用点无需改动即可获得统一错误码。
func errCodeOf(status int, msg string) string {
	s := strings.ToLower(msg)
	switch {
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline") ||
		strings.Contains(s, "timed out") || strings.Contains(s, "超时"):
		return ErrTimeout
	case strings.Contains(s, "站源") || strings.Contains(s, "site") ||
		strings.Contains(s, "播放源") || strings.Contains(s, "订阅"):
		return ErrSite
	case status == 400:
		return ErrBadRequest
	case status == 401 || status == 403:
		return ErrAuth
	case status == 404:
		return ErrNotFound
	case status == 502 || status == 503 || status == 504:
		return ErrUpstream
	default:
		return ErrInternal
	}
}

func ok(w http.ResponseWriter, v any) { writeJSON(w, 200, v) }

// fail 返回带错误码的 JSON 错误响应（全站统一）。
func fail(w http.ResponseWriter, status int, msg string) {
	failWith(w, status, errCodeOf(status, msg), msg)
}

// failWith 允许调用方显式指定错误码。
func failWith(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}

const maskedPassword = "******"

// hBackup 导出整站数据（收藏 / 历史 / 配置 / 偏好 / 网盘源）。
func hBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "只支持 GET")
		return
	}
	var (
		b   []byte
		err error
	)
	if q(r, "redact") == "1" {
		b, err = store.SnapshotRedacted()
	} else {
		b, err = store.Snapshot()
	}
	if err != nil {
		fail(w, 500, "导出备份失败："+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="yezhen-backup.json"`)
	w.WriteHeader(200)
	_, _ = w.Write(b)
}

// hRestore 导入备份（整体替换）。
func hRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "只支持 POST")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		fail(w, 400, "读取备份文件失败："+err.Error())
		return
	}
	if len(raw) > 32<<20-1 {
		fail(w, 400, "备份文件过大（上限 32MB）")
		return
	}
	if err := store.Restore(raw); err != nil {
		fail(w, 400, err.Error())
		return
	}
	ok(w, map[string]any{"ok": true})
}

// hReset 恢复出厂设置。
func hReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "只支持 POST")
		return
	}
	store.Reset()
	ok(w, map[string]any{"ok": true})
}

// guardURL 严格模式：给「内容回显型」接口用（/api/proxy、m3u8 解析）。
// 这类接口会把上游响应原样返回，允许访问内网等于把内网暴露成开放代理。
// 校验失败时写入结构化错误并返回 false，调用方直接 return。
func guardURL(w http.ResponseWriter, raw string) bool {
	if raw == "" {
		return true
	}
	if err := netguard.Check(raw); err != nil {
		failWith(w, http.StatusBadRequest, ErrBadRequest,
			"目标地址不安全："+err.Error()+"（若是你自己的 NAS/内网服务，请把它保存为 WebDAV 或订阅源，"+
				"保存后该域名会自动加入可信列表；或用 -allow-private 启动）")
		return false
	}
	return true
}

// guardSourceURL 源配置模式：给 WebDAV / 订阅 / 直播源 / EPG 等
// 「用户指向自己服务器」的接口用，允许私有/内网地址。
// 这一层不做内网判定，是因为拦在这里会让「家里 NAS」这个主流用法直接不可用；
// 真正需要防的是内容回显型接口，那一层由 guardURL 严格把关。
func guardSourceURL(w http.ResponseWriter, raw string) bool {
	if raw == "" {
		return true
	}
	if err := netguard.CheckSource(raw); err != nil {
		failWith(w, http.StatusBadRequest, ErrBadRequest, "目标地址不合法："+err.Error())
		return false
	}
	return true
}

// RefreshTrustedHosts 把用户已保存的源域名同步给 netguard。
// 导入订阅、保存网盘源、切换直播源/EPG 之后都要调用，否则
// 「公网域名在内网解析成 ULA」的地址仍会被严格模式拒绝。
func RefreshTrustedHosts() {
	seen := make(map[string]bool)
	var out []string
	for _, raw := range store.SourceURLs() {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		h := strings.ToLower(u.Hostname())
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	netguard.SetTrustedHosts(out)
}

func body(r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}

func q(r *http.Request, k string) string { return r.URL.Query().Get(k) }

// ---------- 状态 / 站点 ----------

func hStatus(w http.ResponseWriter, r *http.Request) {
	_, ffmpegReason := FFmpegAvailable()
	ignoreWords := store.IgnoreWords()
	feed := cms.FilterVods(store.Feed(), ignoreWords)
	ok(w, map[string]any{
		"isCustom":      store.IsCustom(),
		"subName":       store.SubName(),
		"configUrl":     store.GetConfigURL(),
		"totalSites":    store.TotalSites(),
		"activeSites":   len(store.ActiveSites()),
		"feedCount":     len(feed),
		"ignoreAthical": ignoreWords, // 订阅根部的屏蔽词表：前端可据此提示
		"lastCrawl":     store.LastCrawlAt(),
		"crawlSummary":  store.CrawlSummary(),
		"liveUrl":       store.LiveURL(),
		"privacyAgreed": store.PrivacyAgreed(),
		"guideDone":     store.GuideDone(),
		// 注入了 Restarter 才在前端显示「重启服务」按钮
		"canRestart": restarter != nil,
		// ffmpeg 可用时，前端才把 MKV 之类的容器交给 /api/remux 转封装
		"remux":       ffmpegReason == "",
		"remuxReason": ffmpegReason,
	})
}

// hHealth 健康检查端点，用于 K8s livenessProbe / readinessProbe。
func hHealth(w http.ResponseWriter, r *http.Request) {
	uptime := int64(time.Since(startTime).Seconds())
	ok(w, map[string]any{
		"status":       "ok",
		"uptime":       uptime,
		"sites":        store.TotalSites(),
		"activeSites":  len(store.ActiveSites()),
		"lastCrawl":    store.LastCrawlAt(),
		"crawlSummary": store.CrawlSummary(),
		"time":         time.Now().Unix(),
	})
}

// hMetrics 性能监控端点，返回运行时指标（请求统计/缓存/内存/连接）。
func hMetrics(w http.ResponseWriter, r *http.Request) {
	ok(w, metrics.Snapshot())
}

// hVersion GET: 返回当前版本信息（appVersion/buildTime/osType/arch）。
func hVersion(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{
		"appVersion": AppVersion,
		"buildTime":  BuildTime,
		"osType":     runtime.GOOS,
		"arch":       runtime.GOARCH,
	})
}

// hUpgradeCheck GET: 检查是否有新版本。
func hUpgradeCheck(w http.ResponseWriter, r *http.Request) {
	if upgrader == nil {
		ok(w, map[string]any{
			"current":    AppVersion,
			"enabled":    false,
			"updateable": false,
			"error":      "本服务未启用在线升级",
		})
		return
	}
	rel, err := upgrader.Check(r.Context())
	if err != nil {
		ok(w, map[string]any{
			"current":    AppVersion,
			"enabled":    true,
			"updateable": false,
			"error":      err.Error(),
		})
		return
	}
	reply := map[string]any{
		"current":    AppVersion,
		"enabled":    true,
		"updateable": rel != nil,
	}
	if rel != nil {
		reply["release"] = rel
		reply["latest"] = rel.Version
	}
	ok(w, reply)
}

// hUpgradeRun POST: 执行升级，通过 SSE 推送进度。
func hUpgradeRun(w http.ResponseWriter, r *http.Request) {
	if upgrader == nil {
		fail(w, http.StatusNotFound, "本服务未启用在线升级")
		return
	}

	// 执行前重新向更新源确认版本，不信任客户端传入的任何 URL。
	rel, err := upgrader.Check(r.Context())
	if err != nil {
		fail(w, http.StatusBadGateway, "无法向更新源确认版本: "+err.Error())
		return
	}
	if rel == nil {
		fail(w, http.StatusConflict, "当前已是最新版本")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, "当前环境不支持 SSE")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	// SSE 写入器：并发安全由调用方保证，这里用锁。
	var mu sync.Mutex
	sse := func(event string, data any) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := json.Marshal(data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		flusher.Flush()
	}

	sse("progress", UpgradeProgress{Stage: StageChecking, Message: "开始升级到 " + rel.Version})
	err = upgrader.Upgrade(r.Context(), rel, func(p UpgradeProgress) {
		sse("progress", p)
	})
	if err != nil {
		sse("error", map[string]any{"message": err.Error()})
		return
	}
	sse("done", map[string]any{
		"version": rel.Version,
		"message": "升级完成，重启服务后生效",
	})
}

// hRestart 执行一次服务重启。
//
//	POST /api/restart
//
// 「怎么重启」不在这里，而是由调用方通过 tvbox.WithRestarter 注入。
// 原地重执行、发信号交给 supervisor、通知编排器重启容器都可以。
// 重启会中断播放、下载与同步，属于高影响操作，前端需二次确认。
func hRestart(w http.ResponseWriter, r *http.Request) {
	if restarter == nil {
		fail(w, http.StatusNotFound, "本服务未启用重启")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(w, http.StatusMethodNotAllowed, "只支持 POST")
		return
	}
	if err := restarter.Restart(r.Context()); err != nil {
		fail(w, http.StatusInternalServerError, "重启失败: "+err.Error())
		return
	}
	ok(w, map[string]any{"ok": true, "message": "重启请求已受理"})
}

func hSites(w http.ResponseWriter, r *http.Request) {
	if store.TotalSites() == 0 {
		crawler.Restore()
	}
	// 生成 ETag（基于站源版本号 + 启用列表）
	explicitKeys := store.EnabledKeys()
	etag := fmt.Sprintf("sites-%d-%d", store.SitesVersion(), len(explicitKeys))
	// 检查 If-None-Match，匹配则返回 304
	if checkETag(w, r, etag) {
		return
	}
	// 若用户从未手动配置过 enabled 列表，默认全部 usable 站源均视为开启，
	// 与 EnabledSites() 的 fallback 逻辑保持一致，让设置页 badge 显示正确。
	useAll := len(explicitKeys) == 0
	enabled := map[string]bool{}
	for _, k := range explicitKeys {
		enabled[k] = true
	}
	sites := store.Sites()
	out := make([]model.Site, len(sites))
	copy(out, sites)
	for i := range out {
		if useAll {
			out[i].Enabled = out[i].Usable
		} else {
			out[i].Enabled = enabled[out[i].Key]
		}
	}
	// 设置缓存 5 分钟
	writeJSONWithCache(w, 200, out, 300, etag)
}

func hSitesEnabled(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Keys []string `json:"keys"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	store.SetEnabledKeys(req.Keys)
	store.SaveFeed(nil) // 清空旧 feed，避免首页显示过期站源的内容
	cms.ClearCache()
	ok(w, map[string]any{"ok": true})
}

// hSitesSpeed 站源测速：对每个可用站源发一次 ?ac=list，只读首包计时。
func hSitesSpeed(w http.ResponseWriter, r *http.Request) {
	type item struct {
		Key  string `json:"key"`
		Name string `json:"name"`
		MS   int    `json:"ms"`
		OK   bool   `json:"ok"`
	}
	sites := store.UsableSites()
	var mu sync.Mutex
	var out []item
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, s := range sites {
		wg.Add(1)
		sem <- struct{}{}
		go func(s model.Site) {
			defer wg.Done()
			defer func() { <-sem }()
			c := cms.New(s)
			u := c.APIURL("ac=list")
			t0 := time.Now()
			ok := false
			if _, err := httpc.TextCtx(r.Context(), u, nil, 8*time.Second); err == nil {
				ok = true
			}
			ms := int(time.Since(t0).Milliseconds())
			// 同步记录健康度
			store.RecordSiteRequest(s.Key, ok, ms)
			mu.Lock()
			out = append(out, item{Key: s.Key, Name: s.Name, MS: ms, OK: ok})
			mu.Unlock()
		}(s)
	}
	wg.Wait()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].OK != out[j].OK {
			return out[i].OK
		}
		return out[i].MS < out[j].MS
	})
	ok(w, out)
}

// hSitesHealth 站源健康度状态汇总。
func hSitesHealth(w http.ResponseWriter, r *http.Request) {
	statuses := store.SiteHealthStatuses()
	ok(w, map[string]any{
		"statuses": statuses,
		"time":     time.Now().Unix(),
	})
}

// ---------- 配置 / 订阅 ----------

func hConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	n, err := crawler.LoadConfigCtx(r.Context(), req.Source)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	cms.ClearCache()
	RefreshTrustedHosts()
	ok(w, map[string]any{"count": n})
}

func hSubscription(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	res, err := crawler.LoadSubscriptionCtx(r.Context(), req.Source)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	cms.ClearCache()
	RefreshTrustedHosts()
	ok(w, res)
}

// ---------- 点播 ----------

func hCategories(w http.ResponseWriter, r *http.Request) {
	siteKey := q(r, "site")
	site := store.Site(siteKey)
	if site == nil {
		fail(w, 400, "站源不存在")
		return
	}
	// 生成 ETag（基于站源版本 + site key）
	etag := fmt.Sprintf("cat-%s-%d", siteKey, store.SitesVersion())
	if checkETag(w, r, etag) {
		return
	}
	c := cms.New(*site)
	t0 := time.Now()
	cats, err := c.CategoriesCtx(r.Context())
	ms := int(time.Since(t0).Milliseconds())
	store.RecordSiteRequest(siteKey, err == nil, ms)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	// 订阅根部 ignoreAthical 词表：所有站源命中关键字的分类都不下发
	cats = cms.FilterCategories(cats, store.IgnoreWords())
	// 缓存 5 分钟
	writeJSONWithCache(w, 200, cats, 300, etag)
}

func hVod(w http.ResponseWriter, r *http.Request) {
	siteKey := q(r, "site")
	site := store.Site(siteKey)
	if site == nil {
		fail(w, 400, "站源不存在")
		return
	}
	tid := q(r, "tid")
	page, _ := strconv.Atoi(q(r, "page"))
	if page <= 0 {
		page = 1
	}
	c := cms.New(*site)
	if ext := q(r, "ext"); ext != "" {
		c.SetExtra(ext)
	}

	// 订阅屏蔽词表：分类入口已经藏掉，这里再兜一层，防止带着旧链接 / 收藏
	// 进来的 tid 直接列出内容（分类接口有 5 分钟缓存，成本很低）
	ignoreWords := store.IgnoreWords()
	if tid != "" && len(ignoreWords) > 0 {
		if cats, e := c.CategoriesCtx(r.Context()); e == nil && cms.IsIgnoredTid(cats, tid, ignoreWords) {
			ok(w, model.VodPage{Page: page, PageCount: 1, Total: 0, Items: []model.Vod{}})
			return
		}
	}

	// 父分类聚合：前端把该父分类的子分类 id 用 children 参数传入，
	// 命中时合并父 + 子分类第一页（按 vod id 去重）。
	var pg model.VodPage
	var err error
	t0 := time.Now()
	if children := q(r, "children"); children != "" {
		ids := []string{tid}
		for _, id := range strings.Split(children, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
		pg, err = c.ListMergedCtx(r.Context(), ids, page)
	} else {
		pg, err = c.ListCtx(r.Context(), tid, page)
	}
	ms := int(time.Since(t0).Milliseconds())
	store.RecordSiteRequest(siteKey, err == nil, ms)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	// 「全部」列表里也可能混进被屏蔽的分类（站源不分分类的最近更新）
	pg.Items = cms.FilterVods(pg.Items, ignoreWords)
	ok(w, pg)
}

func hVodDetail(w http.ResponseWriter, r *http.Request) {
	siteKey := q(r, "site")
	site := store.Site(siteKey)
	if site == nil {
		fail(w, 400, "站源不存在")
		return
	}
	id := q(r, "id")
	c := cms.New(*site)
	t0 := time.Now()
	v, err := c.DetailCtx(r.Context(), id)
	ms := int(time.Since(t0).Milliseconds())
	store.RecordSiteRequest(siteKey, err == nil, ms)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	ok(w, v)
}

// hSearch 多站并发搜索（每批 6，最多 18 站，单站失败不影响整体）。
func hSearch(w http.ResponseWriter, r *http.Request) {
	kw := q(r, "kw")
	if kw == "" {
		ok(w, map[string]any{"list": []model.Vod{}, "sites": 0})
		return
	}
	searchable := searchableSites()
	type result struct {
		site model.Site
		vods []model.Vod
	}
	ch := make(chan result, len(searchable))
	sem := make(chan struct{}, 6)
	for _, s := range searchable {
		sem <- struct{}{}
		go func(s model.Site) {
			defer func() { <-sem }()
			c := cms.New(s)
			ch <- result{s, c.SearchCtx(r.Context(), kw)}
		}(s)
	}
	var list []model.Vod
	alive := 0
	// 搜索结果去重：用 Name+SiteKey 作为唯一键
	seen := map[string]bool{}
	for range searchable {
		res := <-ch
		if len(res.vods) > 0 {
			alive++
			for _, v := range res.vods {
				key := v.Name + "|" + v.SiteKey
				if !seen[key] {
					seen[key] = true
					list = append(list, v)
				}
			}
		}
	}

	// 拼音首字母搜索：关键词是纯 ASCII（如 sgyy）时，站源按中文搜往往返回空，
	// 这里用拼音首字母缩写从「最近更新 feed」里匹配片名，作为本地联想补充。
	if isAsciiLetters(kw) {
		for _, v := range store.Feed() {
			if !seen[v.Name+"|"+v.SiteKey] && pinyin.MatchAbbr(v.Name, kw) {
				seen[v.Name+"|"+v.SiteKey] = true
				list = append(list, v)
			}
		}
	}

	// 搜索命中屏蔽词时同样不展示（含拼音联想补进来的 feed 条目）
	list = cms.FilterVods(list, store.IgnoreWords())
	ok(w, map[string]any{"list": list, "sites": alive, "total": len(searchable)})
}

// searchableSites 取出当前启用且支持搜索的站源，最多 18 个。
func searchableSites() []model.Site {
	sites := store.ActiveSites()
	out := make([]model.Site, 0, len(sites))
	for _, s := range sites {
		if s.Searchable {
			out = append(out, s)
		}
	}
	if len(out) > 18 {
		out = out[:18]
	}
	return out
}

// hSearchStream 流式搜索：按站源逐个返回 NDJSON 事件，前端不必等全部站源。
//
// 事件：
//
//	{"type":"meta","total":18}
//	{"type":"site","siteKey":"...","siteName":"...","items":[...],"done":1,"total":18,"alive":1}
//	{"type":"supplement","items":[...]}   // 拼音首字母从 feed 补充
//	{"type":"done","sites":12,"total":18,"count":130}
func hSearchStream(w http.ResponseWriter, r *http.Request) {
	flusher, okFlush := w.(http.Flusher)
	if !okFlush {
		// 理论上 net/http 都支持；不支持时退回一次性搜索
		hSearch(w, r)
		return
	}
	kw := strings.TrimSpace(q(r, "kw"))
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	send := func(v any) bool {
		if err := enc.Encode(v); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	searchable := searchableSites()
	if !send(map[string]any{"type": "meta", "total": len(searchable)}) {
		return
	}
	if kw == "" {
		_ = send(map[string]any{"type": "done", "sites": 0, "total": 0, "count": 0})
		return
	}

	type result struct {
		site model.Site
		vods []model.Vod
	}
	ch := make(chan result, len(searchable))
	sem := make(chan struct{}, 6)
	ctx := r.Context()
	for _, s := range searchable {
		sem <- struct{}{}
		go func(s model.Site) {
			defer func() { <-sem }()
			vods := cms.New(s).SearchCtx(ctx, kw)
			select {
			case ch <- result{site: s, vods: vods}:
			case <-ctx.Done():
			}
		}(s)
	}

	seen := map[string]bool{}
	alive := 0
	done := 0
	listCount := 0
	for range searchable {
		var res result
		select {
		case <-ctx.Done():
			return
		case res = <-ch:
		}
		done++
		items := cms.FilterVods(res.vods, store.IgnoreWords())
		var fresh []model.Vod
		for _, v := range items {
			key := v.Name + "|" + v.SiteKey
			if seen[key] {
				continue
			}
			seen[key] = true
			fresh = append(fresh, v)
		}
		if len(fresh) > 0 {
			alive++
			listCount += len(fresh)
		}
		if !send(map[string]any{
			"type": "site", "siteKey": res.site.Key, "siteName": res.site.Name,
			"items": fresh, "done": done, "total": len(searchable), "alive": alive,
		}) {
			return
		}
	}

	// 拼音首字母搜索：站源按中文搜往往返回空，用 feed 做本地补充。
	var supplement []model.Vod
	if isAsciiLetters(kw) {
		for _, v := range cms.FilterVods(store.Feed(), store.IgnoreWords()) {
			key := v.Name + "|" + v.SiteKey
			if !seen[key] && pinyin.MatchAbbr(v.Name, kw) {
				seen[key] = true
				supplement = append(supplement, v)
			}
		}
	}
	if len(supplement) > 0 {
		listCount += len(supplement)
		if !send(map[string]any{"type": "supplement", "items": supplement}) {
			return
		}
	}
	_ = send(map[string]any{"type": "done", "sites": alive, "total": len(searchable), "count": listCount})
}

// isAsciiLetters 判断是否为纯 ASCII 字母（可能是拼音首字母缩写）。
func isAsciiLetters(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

// hSuggest 搜索联想：从「最近更新 feed」+「搜索历史」里做片名联想，
// 支持中文前缀/包含、拼音首字母缩写（sgyy→三国演义）、T9 数字串。
func hSuggest(w http.ResponseWriter, r *http.Request) {
	kw := strings.TrimSpace(q(r, "kw"))
	if kw == "" {
		ok(w, []string{})
		return
	}
	seen := map[string]bool{}
	var pool []string
	// 搜索联想同样不能把被屏蔽分类的片名带出来
	for _, v := range cms.FilterVods(store.Feed(), store.IgnoreWords()) {
		if v.Name != "" && !seen[v.Name] {
			seen[v.Name] = true
			pool = append(pool, v.Name)
		}
	}
	for _, k := range store.Keywords() {
		if k != "" && !seen[k] {
			seen[k] = true
			pool = append(pool, k)
		}
	}
	var out []string
	for _, name := range pool {
		if pinyin.MatchAbbr(name, kw) {
			out = append(out, name)
		}
	}
	// 排序：前缀/包含优先，拼音命中的靠后
	sort.SliceStable(out, func(i, j int) bool {
		ci := strings.Contains(out[i], kw)
		cj := strings.Contains(out[j], kw)
		if ci != cj {
			return ci
		}
		pi := strings.HasPrefix(out[i], kw)
		pj := strings.HasPrefix(out[j], kw)
		return pi && !pj
	})
	if len(out) > 12 {
		out = out[:12]
	}
	ok(w, out)
}

func hResolve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	ok(w, resolve.ResolveCtx(r.Context(), req.URL, store.Parses()))
}

func hPinyinAbbr(w http.ResponseWriter, r *http.Request) {
	word := q(r, "word")
	ok(w, map[string]any{"abbrs": pinyin.AbbrsOf(word)})
}

// ---------- 历史 / 收藏 / 关键词 ----------

func hHistory(w http.ResponseWriter, r *http.Request) { ok(w, store.History()) }

func hHistoryPos(w http.ResponseWriter, r *http.Request) {
	var h store.HistItem
	if err := body(r, &h); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	store.UpdateHistoryPos(h)
	ok(w, map[string]any{"ok": true})
}

func hHistoryRemove(w http.ResponseWriter, r *http.Request) {
	var h store.HistItem
	if err := body(r, &h); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	store.RemoveHistory(h)
	ok(w, map[string]any{"ok": true})
}

func hHistoryClear(w http.ResponseWriter, r *http.Request) {
	store.ClearHistory()
	ok(w, map[string]any{"ok": true})
}

func hFavorites(w http.ResponseWriter, r *http.Request) { ok(w, store.Favorites()) }

func hFavToggle(w http.ResponseWriter, r *http.Request) {
	var f store.FavItem
	if err := body(r, &f); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	added := store.ToggleFavorite(f)
	ok(w, map[string]any{"added": added})
}

// ---------- 收藏分组 API ----------

// hFavGroups GET: 获取所有分组列表。
func hFavGroups(w http.ResponseWriter, r *http.Request) {
	groups := store.FavGroupList()
	// 为每个分组统计收藏数量
	favs := store.Favorites()
	countMap := map[string]int{"": 0} // "" = 默认分组
	for _, f := range favs {
		countMap[f.GroupID]++
	}
	type groupWithCount struct {
		store.FavGroup
		Count int `json:"count"`
	}
	out := []groupWithCount{}
	for _, g := range groups {
		out = append(out, groupWithCount{FavGroup: g, Count: countMap[g.ID]})
	}
	ok(w, map[string]any{
		"groups":       out,
		"defaultCount": countMap[""],
		"total":        len(favs),
	})
}

// hFavGroupCreate POST: 创建新分组。
func hFavGroupCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := body(r, &req); err != nil || req.Name == "" {
		fail(w, 400, "缺少分组名称")
		return
	}
	if len(req.Name) > 20 {
		fail(w, 400, "分组名称不能超过 20 个字符")
		return
	}
	g := store.CreateFavGroup(req.Name)
	ok(w, g)
}

// hFavGroupUpdate POST: 修改分组名称。
func hFavGroupUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := body(r, &req); err != nil || req.ID == "" || req.Name == "" {
		fail(w, 400, "缺少参数 id 或 name")
		return
	}
	if !store.UpdateFavGroup(req.ID, req.Name) {
		fail(w, 404, "分组不存在")
		return
	}
	ok(w, map[string]any{"ok": true})
}

// hFavGroupDelete POST: 删除分组（该组收藏自动归入默认分组）。
func hFavGroupDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := body(r, &req); err != nil || req.ID == "" {
		fail(w, 400, "缺少参数 id")
		return
	}
	if !store.DeleteFavGroup(req.ID) {
		fail(w, 404, "分组不存在")
		return
	}
	ok(w, map[string]any{"ok": true})
}

// hFavMove POST: 将收藏移入指定分组。
func hFavMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SiteKey string `json:"siteKey"`
		VodID   string `json:"vodId"`
		GroupID string `json:"groupId"` // 空字符串 = 默认分组
	}
	if err := body(r, &req); err != nil || req.SiteKey == "" || req.VodID == "" {
		fail(w, 400, "缺少参数 siteKey 或 vodId")
		return
	}
	if !store.MoveFav(req.SiteKey, req.VodID, req.GroupID) {
		fail(w, 404, "收藏不存在")
		return
	}
	ok(w, map[string]any{"ok": true})
}

// hFavBatchRemove POST: 批量删除收藏。
func hFavBatchRemove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []store.FavItem `json:"items"`
	}
	if err := body(r, &req); err != nil || len(req.Items) == 0 {
		fail(w, 400, "缺少 items 参数")
		return
	}
	removed := store.BatchRemoveFavorites(req.Items)
	ok(w, map[string]any{"removed": removed})
}

// hFavBatchMove POST: 批量移动收藏到分组。
func hFavBatchMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items   []store.FavItem `json:"items"`
		GroupID string          `json:"groupId"`
	}
	if err := body(r, &req); err != nil || len(req.Items) == 0 {
		fail(w, 400, "缺少 items 参数")
		return
	}
	moved := store.BatchMoveFavorites(req.Items, req.GroupID)
	ok(w, map[string]any{"moved": moved})
}

// hFavImport POST: 批量导入收藏（去重合并）。
func hFavImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []store.FavItem `json:"items"`
	}
	if err := body(r, &req); err != nil || len(req.Items) == 0 {
		fail(w, 400, "缺少 items 参数")
		return
	}
	added, dup := store.ImportFavorites(req.Items)
	ok(w, map[string]any{"added": added, "duplicate": dup})
}

func hKeywords(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ok(w, store.Keywords())
	case http.MethodPost:
		var req struct {
			Kw string `json:"kw"`
		}
		_ = body(r, &req)
		ok(w, store.PushKeyword(req.Kw))
	case http.MethodDelete:
		store.ClearKeywords()
		ok(w, map[string]any{"ok": true})
	default:
		fail(w, 405, "method not allowed")
	}
}

// hKeywordRemove POST: 删除单个搜索历史词。
func hKeywordRemove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kw string `json:"kw"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	ok(w, store.RemoveKeyword(req.Kw))
}

// hHotKeywords GET: 热门搜索词（从 feed 提取）。
func hHotKeywords(w http.ResponseWriter, r *http.Request) {
	ok(w, store.HotKeywords())
}

// ---------- 直播 ----------

func hLiveURL(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ok(w, map[string]string{"url": store.LiveURL()})
	case http.MethodPost:
		var req struct {
			URL string `json:"url"`
		}
		_ = body(r, &req)
		store.SetLiveURL(req.URL)
		RefreshTrustedHosts()
		ok(w, map[string]any{"ok": true})
	}
}

func hLiveSources(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ok(w, store.SubLives())
	case http.MethodPost:
		var req struct {
			Lives []model.RawLive `json:"lives"`
		}
		_ = body(r, &req)
		store.SetSubLives(req.Lives)
		if len(req.Lives) > 0 && store.LiveURL() == "" {
			store.SetLiveURL(req.Lives[0].URL)
		}
		ok(w, map[string]any{"ok": true})
	}
}

// hLiveFavs GET: 返回收藏的直播频道列表。
// hLiveEpg GET /api/live/epg?name=频道名&url=EPG地址（url 省略时用设置里保存的地址）
func hLiveEpg(w http.ResponseWriter, r *http.Request) {
	u := q(r, "url")
	if u == "" {
		u = store.EpgURL()
	}
	if !guardSourceURL(w, u) {
		return
	}
	res, err := live.FetchEPGCtx(r.Context(), u, q(r, "name"))
	if err != nil {
		status, code := 502, ErrUpstream
		if strings.Contains(err.Error(), "尚未配置") || strings.Contains(err.Error(), "缺少频道") {
			status, code = 400, ErrBadRequest
		}
		failWith(w, status, code, err.Error())
		return
	}
	ok(w, res)
}

func hLiveFavs(w http.ResponseWriter, r *http.Request) {
	ok(w, store.LiveFavs())
}

// hLiveFavToggle POST: 切换直播频道收藏状态。
func hLiveFavToggle(w http.ResponseWriter, r *http.Request) {
	var ch model.Channel
	if err := body(r, &ch); err != nil || ch.Name == "" || ch.URL == "" {
		fail(w, 400, "缺少频道信息")
		return
	}
	added := store.ToggleLiveFav(ch)
	ok(w, map[string]any{"added": added})
}

func hLiveChannels(w http.ResponseWriter, r *http.Request) {
	u := q(r, "url")
	if u == "" {
		u = store.LiveURL()
	}
	if u == "" {
		fail(w, 400, "暂无直播源，先去「设置 → 订阅」导入")
		return
	}
	if !guardSourceURL(w, u) {
		return
	}
	groups, err := live.LoadCtx(r.Context(), u, 25*time.Second)
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	root := live.BuildTree(groups)
	ok(w, map[string]any{"root": root, "groups": groups, "url": u})
}

func hLiveRankOne(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	ok(w, liveprobe.RankOne(req.Name, req.URL))
}

func hLiveRank(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items   []liveprobe.LiveScore `json:"items"`
		Workers int                   `json:"workers"` // 并发数，0 自动为 8
		Timeout int                   `json:"timeout"` // 超时秒数，0 无限制
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	workers := req.Workers
	if workers <= 0 {
		workers = 8
	}
	timeout := time.Duration(req.Timeout) * time.Second
	if timeout == 0 {
		timeout = 30 * time.Second // 默认 30s 超时
	}
	ranked := liveprobe.RankAllConcurrent(req.Items, workers, timeout, nil)
	ok(w, liveprobe.Sort(ranked))
}

func hLiveProbeChannels(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channels []model.Channel `json:"channels"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	if len(req.Channels) > 40 {
		req.Channels = req.Channels[:40]
	}
	// 除了数量，还要把具体哪几台连不上回给前端 —— 直播页要按 URL 给这些台
	// 标题加删除线，只回一个数字的话前端没法逐行标记。
	var mu sync.Mutex
	var deadChs []model.Channel
	dead := liveprobe.Channels(req.Channels, func(ch model.Channel, alive bool) {
		if alive {
			return
		}
		mu.Lock()
		deadChs = append(deadChs, ch)
		mu.Unlock()
	}, 4)
	deadURLs := make([]string, 0, len(deadChs))
	for _, ch := range deadChs {
		deadURLs = append(deadURLs, ch.URL)
	}
	ok(w, map[string]any{
		"dead":     dead,
		"total":    len(req.Channels),
		"deadURLs": deadURLs,
	})
}

// hLiveEpgBatch POST /api/live/epg/batch
//
// body: {"names": ["CCTV1", ...], "url": "可选，省略用设置里的 EPG 地址", "force": false}
// 一次拿回整组频道的「正在播出 / 接下来」，直播页抽屉和节目单面板都用它，
// 避免一个频道打一次 /api/live/epg。
func hLiveEpgBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Names []string `json:"names"`
		URL   string   `json:"url"`
		Force bool     `json:"force"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	u := req.URL
	if u == "" {
		u = store.EpgURL()
	}
	if !guardSourceURL(w, u) {
		return
	}
	if len(req.Names) > 1000 {
		req.Names = req.Names[:1000]
	}
	res, err := live.FetchEPGBriefCtx(r.Context(), u, req.Names, req.Force)
	if err != nil {
		status, code := 502, ErrUpstream
		if strings.Contains(err.Error(), "尚未配置") {
			status, code = 400, ErrBadRequest
		}
		failWith(w, status, code, err.Error())
		return
	}
	ok(w, map[string]any{"channels": res})
}

// hPeek 单条流探活（直播换台前用）。
func hPeek(w http.ResponseWriter, r *http.Request) {
	u := q(r, "url")
	if u == "" {
		fail(w, 400, "缺少 url")
		return
	}
	if !guardSourceURL(w, u) {
		return
	}
	alive := live.ProbeCtx(r.Context(), u, 2500*time.Millisecond)
	ok(w, map[string]any{"alive": alive})
}

// ---------- 抓取 / 首页 ----------

func hCrawl(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		processed, total, running := crawler.Progress()
		ok(w, map[string]any{
			"summary":   store.CrawlSummary(),
			"last":      store.LastCrawlAt(),
			"running":   running,
			"processed": processed,
			"total":     total,
		})
	case http.MethodPost:
		var req struct {
			Force bool `json:"force"`
		}
		_ = body(r, &req)
		go crawler.Run(true)
		ok(w, map[string]any{"started": true})
	}
}

func hFeed(w http.ResponseWriter, r *http.Request) {
	// 抓取阶段已经跳过；这里再滤一次，覆盖「订阅后改词表、旧 feed 还在」的情况
	feed := cms.FilterVods(store.Feed(), store.IgnoreWords())
	ok(w, map[string]any{"feed": feed, "deadKeys": store.DeadKeys(), "summary": store.CrawlSummary()})
}

func hQualityMaster(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	if req.URL == "" || !strings.HasPrefix(req.URL, "http") {
		ok(w, []quality.QLevel{})
		return
	}
	if !guardURL(w, req.URL) {
		return
	}
	txt, err := httpc.TextCtx(r.Context(), req.URL, nil, 6*time.Second)
	if err != nil {
		ok(w, []quality.QLevel{})
		return
	}
	ok(w, quality.ParseMaster(txt, req.URL))
}

func hPrefs(w http.ResponseWriter, r *http.Request) {
	// 片头片尾设置按剧生效。带 skipA/skipB（点播是 site+vodId，网盘是 srcId+vodName）
	// 时读写的都是「这部剧」的设置，不带则退回全局默认值。
	skipA, skipB := q(r, "skipA"), q(r, "skipB")
	hasSkipScope := skipA != "" && skipB != ""

	switch r.Method {
	case http.MethodGet:
		curSkip, ownSkip := store.FindSkipCfg(skipA, skipB)
		ok(w, map[string]any{
			"qPref":      store.QPref(),
			"speedPref":  store.SpeedPref(),
			"volumePref": store.VolumePref(),
			"epgUrl":     store.EpgURL(),
			// 全局默认值（没有单独设置过的剧用它）
			"introSkip": store.IntroSkipSec(),
			"outroSkip": store.OutroSkipSec(),
			// 当前这部剧实际生效的值，以及它是否有单独设置
			"curIntroSkip": curSkip.Intro,
			"curOutroSkip": curSkip.Outro,
			"skipOwn":      ownSkip,
			"skipScoped":   hasSkipScope,
			"tapSound":     store.TapSound(),
			"tapVibrate":   store.TapVibrate(),
			"skipCfgCount": store.SkipCfgCount(),
		})
	case http.MethodPost:
		var req map[string]any
		if err := body(r, &req); err != nil {
			fail(w, 400, "参数错误")
			return
		}
		if v, ok := req["qPref"]; ok {
			store.SetQPref(int(toFloat(v)))
		}
		if v, ok := req["speedPref"]; ok {
			store.SetSpeedPref(toFloat(v))
		}
		if v, ok := req["volumePref"]; ok {
			store.SetVolumePref(toFloat(v))
		}
		if v, ok := req["epgUrl"]; ok {
			if s, ok := v.(string); ok {
				store.SetEpgURL(strings.TrimSpace(s))
			}
		}
		// 只有不带 skipA/skipB（即「设置页里改全局默认」）时才写全局值。
		// 否则播放页按剧保存片头片尾时会把全局默认一起改掉，
		// 等于所有剧又被同一套值覆盖 —— 那正是这次要修的问题。
		if !hasSkipScope {
			if v, ok := req["introSkip"]; ok {
				store.SetIntroSkipSec(int(toFloat(v)))
			}
			if v, ok := req["outroSkip"]; ok {
				store.SetOutroSkipSec(int(toFloat(v)))
			}
		}
		// 按剧保存片头片尾：带上 skipA/skipB 时只影响「这部剧」，
		// 两个值都置 0 会删掉本剧记录、回落到全局默认。
		// skipGlobal=1 表示额外把这对值设为所有剧的默认值。
		if hasSkipScope {
			prev, _ := store.FindSkipCfg(skipA, skipB)
			intro, outro := prev.Intro, prev.Outro
			if v, ok := req["introSkip"]; ok {
				intro = int(toFloat(v))
			}
			if v, ok := req["outroSkip"]; ok {
				outro = int(toFloat(v))
			}
			store.SetSkipCfg(skipA, skipB, intro, outro)
			if g, ok := req["skipGlobal"]; ok && toFloat(g) != 0 {
				store.SetIntroSkipSec(intro)
				store.SetOutroSkipSec(outro)
			}
		}
		if v, ok := req["tapSound"]; ok {
			store.SetTapSound(int(toFloat(v)))
		}
		if v, ok := req["tapVibrate"]; ok {
			store.SetTapVibrate(int(toFloat(v)))
		}
		// EPG 地址可能指向内网 NAS，变了就刷新可信域名
		RefreshTrustedHosts()
		ok(w, map[string]any{"ok": true})
	}
}

// hPrefsSkip 管理「某一部剧」的片头片尾跳过设置。
//
//	DELETE /api/prefs/skip?skipA=<site>&skipB=<vodId>   清掉本剧单独设置，回落全局默认
//	GET    /api/prefs/skip?skipA=&skipB=                查本剧当前生效值与来源
func hPrefsSkip(w http.ResponseWriter, r *http.Request) {
	a, b := q(r, "skipA"), q(r, "skipB")
	if a == "" || b == "" {
		fail(w, 400, "缺少 skipA / skipB")
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, own := store.FindSkipCfg(a, b)
		ok(w, map[string]any{"intro": cfg.Intro, "outro": cfg.Outro, "own": own})
	case http.MethodDelete:
		store.DeleteSkipCfg(a, b)
		ok(w, map[string]any{"ok": true})
	default:
		fail(w, 405, "不支持的方法")
	}
}

// toFloat 把 JSON 反序列化出的数值统一转成 float64。
func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	default:
		return 0
	}
}

// ---------- WebDAV ----------

// hWdAuth 用源 id 换出「播放所需的 Basic Auth」。
//
// 为什么需要这个接口：GET /api/webdav/sources 出于安全不回显密码（返回 ******），
// 而播放时前端要拼 `Authorization: Basic base64(user:pass)` 给 /api/proxy。
// 早先前端直接拿列表里的密码拼，掩码上线后拼出 webdav:****** → 上游 401。
// 期间之所以「看起来能用」，是因为 /webdav/sources 被缓存进 IndexedDB，
// 缓存里还是掩码上线前的旧数据；加登录后每次登录都会清缓存，问题才暴露。
//
// 这里只返回 Auth 头（不含明文密码本身以外的东西），且必须通过鉴权。
func hWdAuth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "只支持 GET")
		return
	}
	id := q(r, "id")
	if id == "" {
		fail(w, http.StatusBadRequest, "缺少 id")
		return
	}
	for _, s := range store.WebdavSources() {
		if s.ID != id {
			continue
		}
		// Basic Auth 里用 UTF-8 用户名/密码
		raw := s.User + ":" + s.Pass
		ok(w, map[string]string{
			"auth": base64.StdEncoding.EncodeToString([]byte(raw)),
		})
		return
	}
	fail(w, http.StatusNotFound, "找不到该网盘源")
}

func hWdSources(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// 密码永不回显给前端（即使开了 CORS 白名单）
		srcs := store.WebdavSources()
		out := make([]model.WebdavSource, len(srcs))
		copy(out, srcs)
		for i := range out {
			if out[i].Pass != "" {
				out[i].Pass = maskedPassword
			}
		}
		ok(w, out)
	case http.MethodPost:
		var src model.WebdavSource
		if err := body(r, &src); err != nil {
			fail(w, 400, "参数错误")
			return
		}
		if !guardSourceURL(w, src.URL) {
			return
		}
		// 掩码或留空都表示「沿用已存密码」，避免「查看即清空密码」或存成星号
		resolveWdPass(&src)
		store.SaveWebdavSource(src)
		RefreshTrustedHosts()
		ok(w, map[string]any{"ok": true})
	case http.MethodDelete:
		store.RemoveWebdavSource(q(r, "id"))
		RefreshTrustedHosts()
		ok(w, map[string]any{"ok": true})
	}
}

// resolveWdPass 把「掩码」和「空」都解释成「沿用已保存的密码」。
//
// 背景：GET /api/webdav/sources 出于安全不回显密码，返回的是 maskedPassword。
// 前端把这个值回填进表单后再点「测试连接」，就会拿 "******" 当密码去认证 → 401。
// 保存时同理会把真实密码覆盖成星号。这里统一在服务端兜底：
//   - 传了掩码或留空 → 按 id（其次按 url+user）找回已存的密码；
//   - 找不到对应的已存源（属于新增）→ 保持原样，空密码即匿名访问。
func resolveWdPass(src *model.WebdavSource) {
	if src.Pass != "" && src.Pass != maskedPassword {
		return
	}
	stored := store.WebdavSources()
	norm := func(s string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), "/")) }

	for _, old := range stored {
		if src.ID != "" && old.ID == src.ID {
			src.Pass = old.Pass
			return
		}
	}
	// 前端新增/编辑时可能没带 id，按地址 + 用户名兜底
	for _, old := range stored {
		if norm(old.URL) == norm(src.URL) && old.User == src.User {
			src.Pass = old.Pass
			if src.ID == "" {
				src.ID = old.ID
			}
			return
		}
	}
}

func hWdProbe(w http.ResponseWriter, r *http.Request) {
	var src model.WebdavSource
	if err := body(r, &src); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	if !guardSourceURL(w, src.URL) {
		return
	}
	// 前端可能传来掩码密码，先还原成真实密码再认证
	resolveWdPass(&src)
	n, err := webdav.ProbeCtx(r.Context(), src)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	ok(w, map[string]any{"count": n})
}

func hWdList(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src  model.WebdavSource `json:"src"`
		Path string             `json:"path"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	// 前端传的是列表接口返回的掩码对象，先用服务端存的真实密码还原
	resolveWdPass(&req.Src)
	if req.Path == "" {
		req.Path = webdav.MountHref(req.Src)
	}
	entries, err := webdav.ListCtx(r.Context(), req.Src, req.Path)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	ok(w, entries)
}

func hWdScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src      model.WebdavSource `json:"src"`
		MaxDepth int                `json:"maxDepth"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	if req.MaxDepth <= 0 {
		req.MaxDepth = 4
	}
	// 限制扫描深度上限，防止过深扫描导致 OOM 或超时
	if req.MaxDepth > 8 {
		req.MaxDepth = 8
	}
	resolveWdPass(&req.Src)
	vods := webdav.ScanCtx(r.Context(), req.Src, req.MaxDepth, nil)
	if req.Src.ID != "" {
		store.SaveWebdavScan(req.Src.ID, vods)
	}
	ok(w, vods)
}

func hWdVods(w http.ResponseWriter, r *http.Request) {
	ok(w, store.WebdavScanCache(q(r, "srcId")))
}

func hWdHistory(w http.ResponseWriter, r *http.Request) { ok(w, store.WdHistory()) }

func hWdHistoryUpdate(w http.ResponseWriter, r *http.Request) {
	var h model.WdHistory
	if err := body(r, &h); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	store.UpdateWdHistory(h)
	ok(w, map[string]any{"ok": true})
}

func hWdHistoryRemove(w http.ResponseWriter, r *http.Request) {
	var h model.WdHistory
	if err := body(r, &h); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	store.RemoveWdHistory(h)
	ok(w, map[string]any{"ok": true})
}

func hWdHistoryClear(w http.ResponseWriter, r *http.Request) {
	store.ClearWdHistory()
	ok(w, map[string]any{"ok": true})
}

// ---------- 历史 / 收藏云端同步 ----------

func findWebdavSource(id string) (model.WebdavSource, bool) {
	if id == "" {
		return model.WebdavSource{}, false
	}
	for _, s := range store.WebdavSources() {
		if s.ID == id {
			return s, true
		}
	}
	return model.WebdavSource{}, false
}

// hSyncConfig 读写自动同步配置。
func hSyncConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ok(w, store.GetSyncConfig())
	case http.MethodPost:
		var cfg store.SyncConfig
		if err := body(r, &cfg); err != nil {
			fail(w, 400, "参数错误")
			return
		}
		if cfg.SourceID != "" {
			if _, okSrc := findWebdavSource(cfg.SourceID); !okSrc {
				fail(w, 400, "选择的 WebDAV 网盘不存在")
				return
			}
		}
		store.SetSyncConfig(cfg)
		ok(w, store.GetSyncConfig())
	default:
		fail(w, http.StatusMethodNotAllowed, "不支持的方法")
	}
}

// hSyncUpload 把本机播放历史/收藏写入指定 WebDAV 源的同步文件。
func hSyncUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "只支持 POST")
		return
	}
	var req struct {
		SourceID string `json:"sourceId"`
		Path     string `json:"path"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	src, okSrc := findWebdavSource(req.SourceID)
	if !okSrc {
		fail(w, 400, "请选择一个有效的 WebDAV 网盘")
		return
	}
	syncOpMu.Lock()
	defer syncOpMu.Unlock()
	data, hash, err := uploadCloudSync(src, req.Path)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	cfg := store.GetSyncConfig()
	store.SetSyncState(time.Now().UnixMilli(), cfg.LastMerge, hash, "")
	ok(w, map[string]any{
		"ok": true, "path": webdav.SyncURL(src, req.Path),
		"history":   len(data.History) + len(data.WdHistory),
		"favorites": len(data.Favorites),
		"groups":    len(data.FavGroups),
	})
}

// hSyncDownload 从指定 WebDAV 源读取同步文件并合并到本地（只增不删）。
func hSyncDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "只支持 POST")
		return
	}
	var req struct {
		SourceID string `json:"sourceId"`
		Path     string `json:"path"`
	}
	if err := body(r, &req); err != nil {
		fail(w, 400, "参数错误")
		return
	}
	src, okSrc := findWebdavSource(req.SourceID)
	if !okSrc {
		fail(w, 400, "请选择一个有效的 WebDAV 网盘")
		return
	}
	syncOpMu.Lock()
	defer syncOpMu.Unlock()
	data, exists, err := readCloudSync(src, req.Path)
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	if !exists {
		fail(w, http.StatusNotFound, "云端还没有同步文件")
		return
	}
	if len(data.History) == 0 && len(data.WdHistory) == 0 && len(data.Favorites) == 0 && len(data.FavGroups) == 0 {
		fail(w, 400, "同步文件里没有播放历史或收藏")
		return
	}
	res := store.MergeSync(data)
	cfg := store.GetSyncConfig()
	// 合并改变了本地数据，清掉上传哈希，自动同步下一轮会把合并结果补传
	store.SetSyncState(cfg.LastUpload, time.Now().UnixMilli(), "", "")
	ok(w, map[string]any{"ok": true, "merged": res})
}

// ---------- 直连 / 隐私 ----------

func hDirect(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ok(w, store.DirectList())
	case http.MethodPost:
		var req struct {
			URL string `json:"url"`
		}
		_ = body(r, &req)
		store.PushDirect(req.URL)
		ok(w, map[string]any{"ok": true})
	}
}

func hPrivacy(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ok(w, map[string]any{"agreed": store.PrivacyAgreed(), "guideDone": store.GuideDone()})
	case http.MethodPost:
		var req struct {
			Agree  bool `json:"agree"`
			Guide  bool `json:"guide"`
			Revoke bool `json:"revoke"`
		}
		_ = body(r, &req)
		if req.Agree {
			store.SetPrivacyAgreed(true)
		}
		if req.Revoke {
			store.SetPrivacyAgreed(false)
		}
		if req.Guide {
			store.SetGuideDone()
		}
		ok(w, map[string]any{"ok": true})
	}
}

// ---------- 海报图片代理 ----------

// 图片通常几百 KB，给足超时但不能像视频流一样无限等。
var imageClient = &http.Client{
	Timeout: 12 * time.Second,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("重定向次数过多")
		}
		return netguard.Check(req.URL.String())
	},
}

const maxImageBytes = 8 << 20 // 8MB

// hImg 海报/台标图片代理。
//
// 为什么需要它：
//   - HTTPS 部署下很多站源海报是 http://，浏览器按混合内容直接拦截；
//   - 部分图床做了防盗链，直接 <img src> 会 403；
//   - 让海报走同源 /api/img 后，Service Worker 才能把图片一起缓存，离线时
//     已浏览过的列表仍有封面。
//
// 安全边界与 /api/proxy 一致：严格 SSRF 校验，只回显 image/*，限制大小。
func hImg(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		fail(w, http.StatusMethodNotAllowed, "只支持 GET")
		return
	}
	raw := q(r, "url")
	if raw == "" {
		fail(w, http.StatusBadRequest, "缺少 url")
		return
	}
	if !guardURL(w, raw) {
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, raw, nil)
	if err != nil {
		imgNotFound(w)
		return
	}
	req.Header.Set("User-Agent", httpc.WebUA)
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
	// 很多图床只校验 Referer 的域名，带上源站首页通常就能过防盗链。
	if u, e := url.Parse(raw); e == nil && u.Host != "" {
		req.Header.Set("Referer", u.Scheme+"://"+u.Host+"/")
	}
	resp, err := imageClient.Do(req)
	if err != nil {
		imgNotFound(w)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		imgNotFound(w)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxImageBytes {
		imgNotFound(w)
		return
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if !strings.HasPrefix(ct, "image/") {
		// 上游类型标注不可信时用内容嗅探兜底；仍不是图片就拒绝
		ct = http.DetectContentType(data)
	}
	if !strings.HasPrefix(ct, "image/") {
		imgNotFound(w)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// 万一上游返回 SVG，直接打开代理 URL 时也禁止脚本执行
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	_, _ = w.Write(data)
}

func imgNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "", http.StatusNotFound)
}

// ---------- 视频代理 ----------

// hProxy 视频流代理：透传 Range，重写 m3u8 内的相对/绝对地址，绕开跨域。
func hProxy(w http.ResponseWriter, r *http.Request) {
	target := q(r, "url")
	if target == "" {
		fail(w, http.StatusBadRequest, "缺少 url 参数")
		return
	}
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		fail(w, http.StatusBadRequest, "url 必须以 http:// 或 https:// 开头")
		return
	}
	if !guardURL(w, target) {
		return
	}
	auth := q(r, "auth")
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Header.Set("User-Agent", httpc.WebUA)
	req.Header.Set("Accept", "*/*")
	if auth != "" {
		req.Header.Set("Authorization", "Basic "+auth)
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	res, err := httpc.StreamClient.Do(req)
	if err != nil {
		fail(w, http.StatusBadGateway, "无法连接上游资源："+err.Error())
		return
	}
	defer res.Body.Close()

	ct := res.Header.Get("Content-Type")
	isM3u8 := strings.Contains(ct, "mpegurl") || strings.Contains(ct, "m3u8") ||
		strings.Contains(ct, "x-mpegurl") || strings.Contains(ct, "vnd.apple")

	if o := r.Header.Get("Origin"); OriginAllowed(o, r.Host) {
		w.Header().Set("Access-Control-Allow-Origin", o)
		w.Header().Set("Vary", "Origin")
	}
	w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")

	if isM3u8 {
		// 重写 m3u8，body 长度会变：不透传 Content-Length，让 Go 自动计算。
		// 限制读取大小：正常 m3u8 文件很小（通常 < 1MB），超过 4MB 说明有问题。
		data, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20)) // max 4MB
		// base 用跟随重定向后的最终 URL，而非原始 target：
		// 302 跳转到真实流地址时，m3u8 里的相对分片/子流地址应相对最终 URL 解析，
		// 否则会拼错域名（如 iFan 聚合 → miguvideo 的场景）。
		base := target
		if res.Request != nil && res.Request.URL != nil {
			base = res.Request.URL.String()
		}
		rewritten := rewriteM3u8(string(data), base, auth, tokenFrom(r))
		for _, h := range []string{"Content-Type", "Cache-Control", "ETag", "Last-Modified"} {
			if v := res.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.WriteHeader(res.StatusCode)
		_, _ = w.Write([]byte(rewritten))
		return
	}

	// 非 m3u8（分片/key 等二进制）：透传长度，逐字节转发
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified", "Cache-Control"} {
		if v := res.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

// rewriteM3u8 把 m3u8 里所有 URI（分片行 + #EXT-X-KEY/#EXT-X-MAP/#EXT-X-MEDIA 的 URI 属性）
// 都改成走代理，保证分片、AES 密钥、fMP4 init 段都能正确拉取。
func tokenFrom(r *http.Request) string {
	if t := r.URL.Query().Get("token"); t != "" {
		return t
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return r.Header.Get("X-Auth-Token")
}

func rewriteM3u8(body, base, auth, token string) string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n"), "\n")
	proxyOf := func(uri string) string {
		u := strings.TrimSpace(uri)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			u = absURL(base, u)
		}
		out := "/api/proxy?url=" + url.QueryEscape(u) + proxyAuth(auth)
		// m3u8 内的分片/KEY 地址由浏览器直接发起，无法带自定义头，
		// 因此把访问口令透传到每个子请求 URL 上（仅在开启口令时生效）。
		if token != "" {
			out += "&token=" + url.QueryEscape(token)
		}
		return out
	}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			lines[i] = rewriteUriAttrs(line, proxyOf)
			continue
		}
		// 分片行：整行就是 URI（可能带 KEY 属性尾巴，取第一段）
		uri := trimmed
		if idx := strings.IndexAny(uri, " \t"); idx >= 0 {
			uri = uri[:idx]
		}
		lines[i] = proxyOf(uri)
	}
	return strings.Join(lines, "\n")
}

// uriAttrRe 大小写不敏感，支持双引号和单引号两种写法：
// URI="http://..." 或 uri='http://...'
var uriAttrRe = regexp.MustCompile(`(?i)(URI\s*=\s*)(["'])([^"']*)(["'])`)

// rewriteUriAttrs 重写标签行里 URI="..." 或 URI='...' 的值
// （#EXT-X-KEY / #EXT-X-MAP / #EXT-X-MEDIA 等），大小写不敏感。
func rewriteUriAttrs(line string, proxyOf func(string) string) string {
	return uriAttrRe.ReplaceAllStringFunc(line, func(m string) string {
		parts := uriAttrRe.FindStringSubmatch(m)
		if len(parts) < 5 {
			return m
		}
		// parts[1]=URI= parts[2]=开引号 parts[3]=URI值 parts[4]=闭引号
		return parts[1] + parts[2] + proxyOf(parts[3]) + parts[4]
	})
}

func proxyAuth(auth string) string {
	if auth == "" {
		return ""
	}
	return "&auth=" + url.QueryEscape(auth)
}

func absURL(base, ref string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return u.ResolveReference(r).String()
}

var _ = fmt.Sprintf
