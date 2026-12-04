package api

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/xxl6097/TVBoxWeb/internal/model"
	"github.com/xxl6097/TVBoxWeb/internal/netguard"
	"github.com/xxl6097/TVBoxWeb/internal/store"
)

// 没有站源时也要正常输出 NDJSON 的 meta/done，并且逐行 flush。
func TestSearchStreamEmptySites(t *testing.T) {
	if err := store.Init(filepath.Join(t.TempDir(), "store.json")); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/search/stream?kw=test", nil)
	rr := httptest.NewRecorder()
	hSearchStream(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/x-ndjson; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}
	if cc := rr.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("cache-control = %q", cc)
	}

	sc := bufio.NewScanner(rr.Body)
	var events []map[string]any
	for sc.Scan() {
		var ev map[string]any
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("bad ndjson line %q: %v", sc.Text(), err)
		}
		events = append(events, ev)
	}
	if len(events) < 2 {
		t.Fatalf("expected meta+done, got %#v", events)
	}
	if events[0]["type"] != "meta" {
		t.Fatalf("first event = %#v", events[0])
	}
	if events[len(events)-1]["type"] != "done" {
		t.Fatalf("last event = %#v", events[len(events)-1])
	}
}

// 两个站源中慢的在前、快的在后：流式结果应先收到快的站源，而不是等慢的。
func TestSearchStreamEmitsFastSiteFirst(t *testing.T) {
	if err := store.Init(filepath.Join(t.TempDir(), "store.json")); err != nil {
		t.Fatal(err)
	}
	// httptest 跑在 127.0.0.1，测试中放开内网上游
	netguard.SetConfig(netguard.Config{AllowPrivate: true})
	t.Cleanup(func() { netguard.SetConfig(netguard.Config{}) })

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte(`{"code":1,"list":[{"vod_id":1,"vod_name":"慢站影片"}]}`))
	}))
	defer slow.Close()
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":1,"list":[{"vod_id":2,"vod_name":"快站影片"}]}`))
	}))
	defer fast.Close()

	store.BuildSites(model.RawConfig{Sites: []model.RawSite{
		{Key: "slow", Name: "慢站", API: slow.URL, Searchable: 1},
		{Key: "fast", Name: "快站", API: fast.URL, Searchable: 1},
	}})

	req := httptest.NewRequest(http.MethodGet, "/api/search/stream?kw=test", nil)
	rr := httptest.NewRecorder()
	hSearchStream(rr, req)

	sc := bufio.NewScanner(rr.Body)
	var sites []string
	for sc.Scan() {
		var ev map[string]any
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("bad ndjson line %q: %v", sc.Text(), err)
		}
		if ev["type"] == "site" {
			sites = append(sites, ev["siteKey"].(string))
		}
	}
	if len(sites) != 2 {
		t.Fatalf("expected 2 site events, got %#v", sites)
	}
	if sites[0] != "fast" {
		t.Fatalf("快的站源应先到达，实际顺序 %#v", sites)
	}
}
