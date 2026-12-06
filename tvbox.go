// Package tvbox 提供「夜帧影视」的 Web 服务库，内嵌前端静态资源。
//
// 第三方开发者可直接在自己的 Go 应用中引用本库，一行代码启动一个
// 完整可用的影视聚合点播/直播 Web 服务（Go 后端 + 内嵌 Vue3 前端）。
//
// 用法：
//
//	import "github.com/xxl6097/TVBoxWeb"
//
//	// 最简单：直接启动
//	if err := tvbox.ListenAndServe(":8090"); err != nil {
//		log.Fatal(err)
//	}
//
//	// 或接入自定义 mux / 中间件
//	srv, _ := tvbox.New(tvbox.WithDataDir("./mydata"))
//	http.Handle("/", srv.Handler())
package tvbox

import (
	"compress/gzip"
	"context"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xxl6097/TVBoxWeb/internal/api"
	"github.com/xxl6097/TVBoxWeb/internal/crawler"
	"github.com/xxl6097/TVBoxWeb/internal/store"
	"github.com/xxl6097/TVBoxWeb/internal/upgrade"
	"github.com/xxl6097/TVBoxWeb/internal/ws"
)

//go:embed all:dist
var distFS embed.FS

// 全局初始化保护：ws.Init / SetStartTime / SetWSHub 只需执行一次。
var (
	initOnce sync.Once
	initErr  error
)

// Server 代表一个「夜帧影视」Web 服务实例。
type Server struct {
	opts      Options
	mux       *http.ServeMux
	stop      chan struct{}
	closeOnce sync.Once
}

// Options 是库的配置项，通过 Option 函数式选项设置。
type Options struct {
	// DataDir 数据目录，配置/历史/收藏等存为 DataDir/store.json。
	// 默认 "data"。
	DataDir string

	// Logger 日志输出，默认 log.Default()。
	Logger *log.Logger

	// Upgrader 在线升级实现。未设置时升级接口返回「未启用」。
	Upgrader upgrade.Upgrader

	// Restarter 重启服务实现。未设置时 /api/restart 返回「未启用」，
	// 前端也不显示「重启服务」按钮。与 Upgrader 相互独立。
	Restarter upgrade.Restarter

	// Version 当前版本号，用于升级检测对比。默认 AppVersion。
	Version string

	// AuthToken 访问口令。非空时 /api/* 与 /ws 必须携带
	// Authorization: Bearer <token> 或 X-Auth-Token: <token>。
	// 默认空（兼容原有单机部署）。
	AuthToken string

	// LoginUser / LoginPass 账号密码登录。两者都非空时启用登录页：
	// 前端路由会先跳到 /login，登录成功后拿到 HttpOnly 会话 Cookie。
	// 与 AuthToken 可以同时使用（任一通过即放行），都为空则不鉴权。
	LoginUser string
	LoginPass string

	// CookieSecure 给会话 Cookie 加 Secure 标记。
	// 默认 false 兼容家用 HTTP 部署；服务端会自动依据 r.TLS / X-Forwarded-Proto
	// 判断 HTTPS，所以只有在「HTTPS 但反代不透传协议头」时才需要显式打开。
	CookieSecure bool

	// AllowedOrigins 额外允许的 CORS / WebSocket 来源（同源始终允许）。
	AllowedOrigins []string

	// AllowPrivateUpstreams 允许服务端请求内网地址（家用 NAS / 内网订阅源）。
	// 默认 false：/api/proxy 等回显型接口拒绝私有 IP，防 SSRF。
	AllowPrivateUpstreams bool

	// AllowedHosts 上游域名白名单，空表示不限制（仍做私网校验）。
	AllowedHosts []string

	// IgnoreWords 库级默认屏蔽词：分类名 / 类型名包含任意词即隐藏。
	// 与订阅根部的 ignoreAthical 合并生效（默认词在前，自动去重）。
	IgnoreWords []string
}

// Option 函数式配置项。
type Option func(*Options)

// WithDataDir 设置数据目录。
func WithDataDir(dir string) Option {
	return func(o *Options) { o.DataDir = dir }
}

// WithLogger 设置日志器。
func WithLogger(l *log.Logger) Option {
	return func(o *Options) { o.Logger = l }
}

// 升级相关类型的公开别名，允许外部包实现 Upgrader 接口（同 v1.3.x 兼容层）。
type (
	Release         = upgrade.Release
	UpgradeProgress = upgrade.UpgradeProgress
	UpgradeStage    = upgrade.UpgradeStage
	Upgrader        = upgrade.Upgrader
	Restarter       = upgrade.Restarter
	RestarterFunc   = upgrade.RestarterFunc
)

// 升级阶段常量
const (
	StageChecking    = upgrade.StageChecking
	StageDownloading = upgrade.StageDownloading
	StageVerifying   = upgrade.StageVerifying
	StageReplacing   = upgrade.StageReplacing
	StageDone        = upgrade.StageDone
)

// WithUpgrader 注入在线升级实现（复刻 gofs.WithUpgrader）。
func WithUpgrader(u Upgrader) Option {
	return func(o *Options) { o.Upgrader = u }
}

// WithRestarter 注入「重启服务」的实现。
//
// 不注入（默认）＝ 这个部署不提供重启：界面不显示「重启服务」按钮，
// /api/restart 返回「未启用」。与 WithUpgrader 相互独立。
func WithRestarter(r Restarter) Option {
	return func(o *Options) { o.Restarter = r }
}

// WithVersion 设置当前版本号（升级检测时与远端比较）。
func WithVersion(v string) Option {
	return func(o *Options) { o.Version = v }
}

// WithAuthToken 开启访问口令保护（公网部署建议设置）。
func WithAuthToken(token string) Option {
	return func(o *Options) { o.AuthToken = strings.TrimSpace(token) }
}

// WithCookieSecure 强制会话 Cookie 带 Secure 标记。
// 仅在「HTTPS 部署但反向代理不透传 X-Forwarded-Proto」时需要打开；
// 注意 HTTP 访问时打开会导致浏览器丢弃 Cookie、登录后立刻被踢回登录页。
func WithCookieSecure(on bool) Option {
	return func(o *Options) { o.CookieSecure = on }
}

// WithLogin 开启账号密码登录。
// 用户名与密码都非空才生效；任一项为空视为不启用，避免半配置导致「永远登不进去」。
func WithLogin(user, pass string) Option {
	return func(o *Options) {
		u, p := strings.TrimSpace(user), pass
		if u == "" || p == "" {
			o.LoginUser, o.LoginPass = "", ""
			return
		}
		o.LoginUser, o.LoginPass = u, p
	}
}

// WithAllowedOrigins 设置额外的 CORS / WebSocket 允许来源。
func WithAllowedOrigins(origins ...string) Option {
	return func(o *Options) { o.AllowedOrigins = origins }
}

// WithAllowPrivateUpstreams 允许请求内网上游（家庭 NAS 场景）。
func WithAllowPrivateUpstreams(allow bool) Option {
	return func(o *Options) { o.AllowPrivateUpstreams = allow }
}

// WithAllowedHosts 限制上游域名白名单。
func WithAllowedHosts(hosts ...string) Option {
	return func(o *Options) { o.AllowedHosts = hosts }
}

// WithIgnoreWords 设置库级默认屏蔽词（分类名 / 类型名关键字）。
// 订阅根部的 ignoreAthical 会在此基础上追加，二者取并集后统一过滤。
func WithIgnoreWords(words ...string) Option {
	return func(o *Options) { o.IgnoreWords = words }
}

// Version 返回当前版本号（可通过 ldflags -X 注入 internal/api.AppVersion）。
func Version() string {
	return api.AppVersion
}

// 默认初始化：只跑一次，线程安全。
func ensureInit() error {
	initOnce.Do(func() {
		api.SetStartTime(time.Now())
		ws.Init()
		api.SetWSHub(ws.GlobalHub)
	})
	return initErr
}

// New 创建一个服务器实例。所有 Option 均在此时生效。
func New(opts ...Option) (*Server, error) {
	o := Options{
		DataDir: "data",
		Logger:  log.Default(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	if err := ensureInit(); err != nil {
		return nil, err
	}

	// 安全配置必须在任何请求进来之前注入
	api.SetSecurity(api.SecurityConfig{
		AuthToken:             o.AuthToken,
		LoginUser:             o.LoginUser,
		LoginPass:             o.LoginPass,
		CookieSecure:          o.CookieSecure,
		AllowedOrigins:        o.AllowedOrigins,
		AllowPrivateUpstreams: o.AllowPrivateUpstreams,
		AllowedHosts:          o.AllowedHosts,
		Logger:                o.Logger,
	})
	ws.SetOriginChecker(api.OriginAllowed)
	// 新版本能正常启动才清理上一版 .backup，否则可用它手工回滚
	upgrade.ConfirmStartup()

	// 注入升级/重启实现与版本号
	api.SetUpgrader(o.Upgrader)
	api.SetRestarter(o.Restarter)
	if o.Version != "" {
		api.AppVersion = o.Version
	}

	// 数据文件
	dataFile := filepath.Join(o.DataDir, "store.json")
	if err := store.Init(dataFile); err != nil {
		return nil, fmt.Errorf("tvbox: 加载数据失败: %w", err)
	}
	// 库级默认屏蔽词必须先于订阅恢复与请求注入：
	// IgnoreWords() 会把它与订阅 ignoreAthical 合并成最终词表。
	store.SetDefaultIgnoreWords(o.IgnoreWords)

	// 启动时恢复缓存站点列表
	if store.TotalSites() == 0 {
		crawler.Restore()
	}

	// store 就绪后再同步可信域名（含网盘源/订阅/直播/EPG），
	// 否则「NAS 公网域名在内网解析成 ULA」会被严格模式拒绝。
	api.RefreshTrustedHosts()

	s := &Server{opts: o, mux: api.Handler(), stop: make(chan struct{})}

	// WebSocket 端点
	wsHandler := ws.NewHandler(ws.GlobalHub)
	s.mux.HandleFunc("/ws", wsHandler.ServeWS)

	// 内嵌前端静态资源
	if err := s.mountStatic(); err != nil {
		return nil, err
	}

	// 播放历史/收藏的 WebDAV 自动同步（启动合并 + 定时上传）
	api.StartSyncWorker(s.stop, o.Logger)

	return s, nil
}

// mountStatic 挂载内嵌前端静态资源到根路径。
func (s *Server) mountStatic() error {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return fmt.Errorf("tvbox: 内嵌前端资源不可用: %w", err)
	}
	s.mux.Handle("/", staticMiddleware(http.FileServer(http.FS(sub))))
	return nil
}

// staticMiddleware 给内嵌前端加两件基础设施：
//  1. 按路径设置 Cache-Control：带 hash 的 /assets/* 一年 immutable，
//     index.html 每次协商，避免发版后用户一直用旧壳；
//  2. 对 JS/CSS/HTML/JSON/SVG 等文本资源做 gzip（未预压缩时），
//     首屏约 1.6MB 的原始资源可以压到 1/4 左右。
func staticMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cw := &staticCacheWriter{ResponseWriter: w, cache: staticCacheControl(r.URL.Path)}
		// Range 请求（媒体/分片）不压缩，避免破坏字节范围语义。
		if r.Header.Get("Range") == "" && acceptsGzip(r) && compressibleStatic(r.URL.Path) {
			cw.Header().Add("Vary", "Accept-Encoding")
			gz := gzipPool.Get().(*gzip.Writer)
			gz.Reset(cw)
			gw := &gzipStaticWriter{ResponseWriter: cw, gz: gz}
			next.ServeHTTP(gw, r)
			if gw.wroteBody {
				_ = gz.Close()
			}
			gzipPool.Put(gz)
			return
		}
		next.ServeHTTP(cw, r)
	})
}

// staticCacheWriter 只在成功响应上写缓存头；404 等错误不缓存，
// 否则发版后旧 index.html 引用的已删除 hash 资源会被缓存一年。
type staticCacheWriter struct {
	http.ResponseWriter
	cache     string
	wroteHead bool
}

func (w *staticCacheWriter) WriteHeader(code int) {
	if w.wroteHead {
		return
	}
	w.wroteHead = true
	if code >= 400 {
		w.Header().Set("Cache-Control", "no-store")
	} else if w.cache != "" {
		w.Header().Set("Cache-Control", w.cache)
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *staticCacheWriter) Write(b []byte) (int, error) {
	if !w.wroteHead {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *staticCacheWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

var gzipPool = sync.Pool{
	New: func() any { return gzip.NewWriter(io.Discard) },
}

type gzipStaticWriter struct {
	http.ResponseWriter
	gz        *gzip.Writer
	wroteHead bool
	wroteBody bool
}

func (w *gzipStaticWriter) WriteHeader(code int) {
	if w.wroteHead {
		return
	}
	w.wroteHead = true
	// 压缩后长度由 gzip 流决定，FileServer 预设的 Content-Length 必须去掉。
	w.Header().Del("Content-Length")
	w.Header().Set("Content-Encoding", "gzip")
	w.ResponseWriter.WriteHeader(code)
}

func (w *gzipStaticWriter) Write(b []byte) (int, error) {
	if !w.wroteHead {
		w.WriteHeader(http.StatusOK)
	}
	w.wroteBody = true
	return w.gz.Write(b)
}

// Flush 让 http.FileServer 的流式写入在需要时仍可用（静态资源目前用不到，
// 但保留正确的接口行为，避免以后换 Handler 时静默丢数据）。
func (w *gzipStaticWriter) Flush() {
	_ = w.gz.Flush()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func staticCacheControl(path string) string {
	switch {
	case strings.HasPrefix(path, "/assets/"):
		return "public, max-age=31536000, immutable"
	case path == "/" || path == "/index.html" || path == "/sw.js" || strings.HasSuffix(path, ".html"):
		return "no-cache"
	case strings.HasPrefix(path, "/icons/") || path == "/manifest.json":
		return "public, max-age=86400"
	default:
		return "public, max-age=3600"
	}
}

func compressibleStatic(path string) bool {
	if path == "/" || strings.HasSuffix(path, "/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".js", ".mjs", ".css", ".json", ".svg", ".xml", ".txt", ".map", ".webmanifest":
		return true
	}
	return false
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		p := strings.TrimSpace(part)
		if p == "gzip" || strings.HasPrefix(p, "gzip;") {
			// 显式 q=0 表示客户端拒绝
			if strings.Contains(p, "q=0") {
				return false
			}
			return true
		}
	}
	return false
}

// Handler 返回完整的 http.Handler（含全部 API 与内嵌前端）。
//
// 可嵌入到自定义 mux、net/http 或任意支持 http.Handler 的框架中。
func (s *Server) Handler() http.Handler {
	return api.CORS(s.mux)
}

// ListenAndServe 在指定地址启动服务并阻塞，直到出错或服务关闭。
//
//	addr 形如 ":8090"、"127.0.0.1:9000"。
func (s *Server) ListenAndServe(addr string) error {
	// 后台定时抓取：启动先跑一轮，之后按 CrawlInterval 常驻调度
	s.startScheduler()

	srv := &http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// 视频流为长连接，不设整体 WriteTimeout；用 IdleTimeout 兜底
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}

	// SIGINT/SIGTERM 优雅退出：先停止接收新请求，再让在途请求收尾
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		s.opts.Logger.Printf("收到退出信号，正在优雅关闭…")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	s.opts.Logger.Printf("夜帧影视 Web 服务已启动：http://localhost%s", addr)
	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		err = nil
	}
	_ = s.Close()
	return err
}

// startScheduler 常驻定时抓取：修复原先「只在启动时检查一次」的问题。
func (s *Server) startScheduler() {
	go func() {
		if store.TotalSites() > 0 {
			crawler.MaybeRun()
		}
		t := time.NewTicker(crawler.CrawlInterval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				crawler.MaybeRun()
			case <-s.stop:
				return
			}
		}
	}()
}

// Close 释放资源（停止调度器、关闭 WebSocket Hub）。幂等，可重复调用。
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		if s.stop != nil {
			close(s.stop)
		}
		ws.Shutdown()
	})
	return nil
}

// ListenAndServe 是包级便捷函数：用默认配置在 addr 启动服务并阻塞。
func ListenAndServe(addr string, opts ...Option) error {
	srv, err := New(opts...)
	if err != nil {
		return err
	}
	return srv.ListenAndServe(addr)
}

// Handler 是包级便捷函数：返回一个用默认配置构建的 http.Handler。
func Handler(opts ...Option) (http.Handler, error) {
	srv, err := New(opts...)
	if err != nil {
		return nil, err
	}
	return srv.Handler(), nil
}
