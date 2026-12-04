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
