package crawler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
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

func siteCfg(ignore any) map[string]any {
	return map[string]any{
		"name":          "测试订阅",
		"ignoreAthical": ignore,
		"sites": []map[string]any{
			{"key": "s1", "name": "站一", "type": 1, "api": "http://example.com/api.php/provide/vod", "searchable": 1},
		},
	}
}

// 订阅根部 ignoreAthical 是字符串数组：必须落盘、重启后仍在、并且能从缓存配置恢复。
func TestSubscriptionIgnoreWords(t *testing.T) {
	path := newTestStore(t)
	want := []string{"伦理片", "港台三级", "两性课堂"}
	srv := jsonServer(t, siteCfg(want))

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
	if got := store.IgnoreWords(); !slices.Equal(got, want) {
		t.Fatalf("词表期望 %v，实际 %v", want, got)
	}

	// 模拟重启：重新读同一个数据文件，词表应该还在
	if err := store.Init(path); err != nil {
		t.Fatal(err)
	}
	if got := store.IgnoreWords(); !slices.Equal(got, want) {
		t.Fatalf("词表没有落盘，重启后是 %v", got)
	}

	// Restore 用缓存里的配置原文恢复（启动时站源列表就是这么回来的）
	store.SetIgnoreWords(nil)
	if len(store.IgnoreWords()) != 0 {
		t.Fatal("清空词表失败")
	}
	if !Restore() {
		t.Fatal("Restore 应从缓存配置恢复站源")
	}
	if got := store.IgnoreWords(); !slices.Equal(got, want) {
		t.Fatalf("Restore 没有从缓存配置恢复词表，实际 %v", got)
	}
}

// 再次导入不带该字段的订阅：词表必须清空，不能残留。
func TestSubscriptionIgnoreWordsTurnOff(t *testing.T) {
	newTestStore(t)
	on := jsonServer(t, siteCfg([]string{"伦理片"}))
	if _, err := LoadSubscriptionCtx(context.Background(), on.URL); err != nil {
		t.Fatal(err)
	}
	if len(store.IgnoreWords()) != 1 {
		t.Fatal("首次导入应写入词表")
	}
	off := jsonServer(t, siteCfg(nil))
	if _, err := LoadSubscriptionCtx(context.Background(), off.URL); err != nil {
		t.Fatal(err)
	}
	if len(store.IgnoreWords()) != 0 {
		t.Fatalf("导入不带词表的订阅后应清空，实际 %v", store.IgnoreWords())
	}
}

// 老写法 "ignoreAthical": true 仍要能用（等价于屏蔽所有「伦理」分类）。
func TestSubscriptionIgnoreWordsLegacyBool(t *testing.T) {
	newTestStore(t)
	srv := jsonServer(t, siteCfg(true))
	if _, err := LoadSubscriptionCtx(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	words := store.IgnoreWords()
	if !slices.Contains(words, "伦理") {
		t.Fatalf("老写法 true 应转成含「伦理」的词表，实际 %v", words)
	}
}

// 直接导入 TVBox 配置（非订阅接口）也要认这个根部词表。
func TestLoadConfigIgnoreWords(t *testing.T) {
	newTestStore(t)
	srv := jsonServer(t, siteCfg([]string{"两性课堂"}))
	if _, err := LoadConfigCtx(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if got := store.IgnoreWords(); !slices.Equal(got, []string{"两性课堂"}) {
		t.Fatalf("LoadConfig 没有读取 ignoreAthical，实际 %v", got)
	}
}
