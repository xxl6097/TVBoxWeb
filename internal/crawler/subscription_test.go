package crawler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/xxl6097/TVBoxWeb/internal/store"
)

// newTestStore 把 store 指到临时文件，避免污染真实数据，并返回路径用于模拟重启。
func newTestStore(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "store.json")
	if err := store.Init(p); err != nil {
		t.Fatal(err)
	}
	return p
}

func jsonServer(t *testing.T, cfg map[string]any) *httptest.Server {
	t.Helper()
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func siteCfg(ignore bool) map[string]any {
	return map[string]any{
		"name":          "测试订阅",
		"ignoreAthical": ignore,
		"sites": []map[string]any{
			{"key": "s1", "name": "站一", "type": 1, "api": "http://example.com/api.php/provide/vod", "searchable": 1},
		},
	}
}

// 订阅根部 ignoreAthical=true 时必须落盘、重启后仍在、并且能从缓存配置恢复。
func TestSubscriptionIgnoreAthical(t *testing.T) {
	path := newTestStore(t)
	srv := jsonServer(t, siteCfg(true))

	res, err := LoadSubscriptionCtx(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("载入订阅失败: %v", err)
	}
	if res.Name != "测试订阅" || res.Sites != 1 {
		t.Fatalf("订阅结果不对: %+v", res)
	}
	if store.TotalSites() != 1 {
		t.Fatalf("站源数期望 1，实际 %d", store.TotalSites())
	}
	if !store.IgnoreAthical() {
		t.Fatal("ignoreAthical=true 没有生效")
	}

	// 模拟重启：重新读同一个数据文件，开关应该还在
	if err := store.Init(path); err != nil {
		t.Fatal(err)
	}
	if !store.IgnoreAthical() {
		t.Fatal("ignoreAthical 没有落盘，重启后丢掉了")
	}

	// Restore 用缓存里的配置原文恢复（启动时站源列表就是这么回来的）
	store.SetIgnoreAthical(false)
	if store.IgnoreAthical() {
		t.Fatal("关闭开关失败")
	}
	if !Restore() {
		t.Fatal("Restore 应从缓存配置恢复站源")
	}
	if !store.IgnoreAthical() {
		t.Fatal("Restore 没有从缓存配置恢复 ignoreAthical")
	}
}

// 再次导入一份不开开关的订阅：开关必须跟着关掉，不能残留。
func TestSubscriptionIgnoreAthicalTurnOff(t *testing.T) {
	newTestStore(t)
	on := jsonServer(t, siteCfg(true))
	if _, err := LoadSubscriptionCtx(context.Background(), on.URL); err != nil {
		t.Fatal(err)
	}
	if !store.IgnoreAthical() {
		t.Fatal("首次导入应打开开关")
	}
	off := jsonServer(t, siteCfg(false))
	if _, err := LoadSubscriptionCtx(context.Background(), off.URL); err != nil {
		t.Fatal(err)
	}
	if store.IgnoreAthical() {
		t.Fatal("导入不带的订阅后开关应关闭")
	}
}

// 直接导入 TVBox 配置（非订阅接口）也要认这个根部开关。
func TestLoadConfigIgnoreAthical(t *testing.T) {
	newTestStore(t)
	srv := jsonServer(t, siteCfg(true))
	if _, err := LoadConfigCtx(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if !store.IgnoreAthical() {
		t.Fatal("LoadConfig 没有读取 ignoreAthical")
	}
}
