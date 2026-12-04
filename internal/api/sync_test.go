package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/xxl6097/TVBoxWeb/internal/model"
	"github.com/xxl6097/TVBoxWeb/internal/store"
)

// 上传到 WebDAV 后清空本地，再从云端下载，历史和收藏应恢复。
func TestSyncUploadDownload(t *testing.T) {
	var mu sync.Mutex
	var cloud []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			cloud = b
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			if cloud == nil {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(cloud)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	if err := store.Init(filepath.Join(t.TempDir(), "store.json")); err != nil {
		t.Fatal(err)
	}
	store.SaveWebdavSource(model.WebdavSource{ID: "sync", Name: "sync", URL: srv.URL, User: "u", Pass: "p"})
	store.UpdateHistoryPos(store.HistItem{SiteKey: "s1", VodID: "1", Name: "测试影片", EpIndex: 2, Pos: 1234, Dur: 5000})
	store.ToggleFavorite(store.FavItem{SiteKey: "s1", VodID: "1", Name: "测试影片"})

	post := func(path string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"sourceId": "sync", "path": "/yezhen-sync.json"})
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		if path == "/api/sync/upload" {
			hSyncUpload(rr, req)
		} else {
			hSyncDownload(rr, req)
		}
		return rr
	}

	if rr := post("/api/sync/upload"); rr.Code != http.StatusOK {
		t.Fatalf("upload status=%d body=%s", rr.Code, rr.Body.String())
	}
	mu.Lock()
	if len(cloud) == 0 {
		mu.Unlock()
		t.Fatal("WebDAV 未收到同步文件")
	}
	mu.Unlock()

	// 模拟另一台设备：本地清空后拉取云端
	if err := store.Init(filepath.Join(t.TempDir(), "store2.json")); err != nil {
		t.Fatal(err)
	}
	store.SaveWebdavSource(model.WebdavSource{ID: "sync", Name: "sync", URL: srv.URL, User: "u", Pass: "p"})
	if _, ok := store.FindHistory("s1", "1"); ok {
		t.Fatal("清空后不应还有本地历史")
	}
	rr := post("/api/sync/download")
	if rr.Code != http.StatusOK {
		t.Fatalf("download status=%d body=%s", rr.Code, rr.Body.String())
	}
	h, ok := store.FindHistory("s1", "1")
	if !ok || h.Pos != 1234 || h.Name != "测试影片" {
		t.Fatalf("历史未恢复: %+v ok=%v", h, ok)
	}
	found := false
	for _, f := range store.Favorites() {
		if f.SiteKey == "s1" && f.VodID == "1" {
			found = true
		}
	}
	if !found {
		t.Fatal("收藏未恢复")
	}
	if !strings.Contains(rr.Body.String(), `"favoritesAdded":1`) {
		t.Fatalf("合并结果不符: %s", rr.Body.String())
	}
}

func TestSyncConfigAPI(t *testing.T) {
	if err := store.Init(filepath.Join(t.TempDir(), "store.json")); err != nil {
		t.Fatal(err)
	}
	store.SaveWebdavSource(model.WebdavSource{ID: "sync", Name: "sync", URL: "https://dav.example.com"})

	body := strings.NewReader(`{"sourceId":"sync","path":"/yezhen-sync.json","autoUpload":true,"mergeOnStart":true,"intervalMin":10}`)
	req := httptest.NewRequest(http.MethodPost, "/api/sync/config", body)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	hSyncConfig(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("save config status=%d body=%s", rr.Code, rr.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/sync/config", nil)
	rr = httptest.NewRecorder()
	hSyncConfig(rr, req)
	if !strings.Contains(rr.Body.String(), `"autoUpload":true`) || !strings.Contains(rr.Body.String(), `"intervalMin":10`) {
		t.Fatalf("config response = %s", rr.Body.String())
	}
}

// 自动同步：先合并云端再上传；内容没变时不重复上传。
func TestAutoSyncMergeThenUpload(t *testing.T) {
	var mu sync.Mutex
	var cloud []byte
	var puts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			puts++
			cloud, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			if cloud == nil {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(cloud)
		}
	}))
	defer srv.Close()

	if err := store.Init(filepath.Join(t.TempDir(), "store.json")); err != nil {
		t.Fatal(err)
	}
	src := model.WebdavSource{ID: "sync", Name: "sync", URL: srv.URL}
	store.SaveWebdavSource(src)
	store.UpdateHistoryPos(store.HistItem{SiteKey: "s1", VodID: "1", Name: "影片", EpIndex: 1, Pos: 100, Dur: 1000})

	cfg := store.GetSyncConfig()
	cfg.SourceID = "sync"
	cfg.Path = "/yezhen-sync.json"
	if err := autoSyncOnce(src, cfg); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	firstPuts := puts
	if len(cloud) == 0 {
		mu.Unlock()
		t.Fatal("首次自动同步未上传")
	}
	mu.Unlock()
	if firstPuts != 1 {
		t.Fatalf("首次应上传 1 次，实际 %d", firstPuts)
	}

	// 内容没变：第二次不应再写云端
	cfg = store.GetSyncConfig()
	if err := autoSyncOnce(src, cfg); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if puts != firstPuts {
		mu.Unlock()
		t.Fatalf("内容未变却重复上传: %d -> %d", firstPuts, puts)
	}
	mu.Unlock()

	// 本地进度变化：应合并云端后重新上传
	store.UpdateHistoryPos(store.HistItem{SiteKey: "s1", VodID: "1", Name: "影片", EpIndex: 1, Pos: 800, Dur: 1000})
	cfg = store.GetSyncConfig()
	if err := autoSyncOnce(src, cfg); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if puts <= firstPuts {
		mu.Unlock()
		t.Fatal("本地变化后未重新上传")
	}
	mu.Unlock()
}
