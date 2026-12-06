package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xxl6097/TVBoxWeb/internal/store"
)

type fakeRestarter struct {
	called int
	err    error
}

func (f *fakeRestarter) Restart(context.Context) error {
	f.called++
	return f.err
}

func TestRestartDisabledReturns404(t *testing.T) {
	SetRestarter(nil)
	t.Cleanup(func() { SetRestarter(nil) })

	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/restart", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未注入 Restarter 应返回 404，实际 %d", rec.Code)
	}
}

func TestRestartOnlyPost(t *testing.T) {
	SetRestarter(&fakeRestarter{})
	t.Cleanup(func() { SetRestarter(nil) })

	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/restart", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/restart 应返回 405，实际 %d", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != http.MethodPost {
		t.Fatalf("Allow 头期望 POST，实际 %q", got)
	}
}

func TestRestartCallsRestarter(t *testing.T) {
	fr := &fakeRestarter{}
	SetRestarter(fr)
	t.Cleanup(func() { SetRestarter(nil) })

	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/restart", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("重启应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if fr.called != 1 {
		t.Fatalf("Restarter 应被调用一次，实际 %d", fr.called)
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("响应应包含 ok=true: %s", rec.Body.String())
	}
}

func TestRestartErrorReturns500(t *testing.T) {
	SetRestarter(&fakeRestarter{err: errors.New("权限不足")})
	t.Cleanup(func() { SetRestarter(nil) })

	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/restart", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("重启失败应返回 500，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "权限不足") {
		t.Fatalf("响应应包含失败原因: %s", rec.Body.String())
	}
}

func TestStatusReportsCanRestart(t *testing.T) {
	if err := store.Init(filepath.Join(t.TempDir(), "store.json")); err != nil {
		t.Fatal(err)
	}

	SetRestarter(nil)
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if strings.Contains(rec.Body.String(), `"canRestart":true`) {
		t.Fatalf("未注入 Restarter 时 canRestart 应为 false: %s", rec.Body.String())
	}

	SetRestarter(&fakeRestarter{})
	t.Cleanup(func() { SetRestarter(nil) })
	rec = httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if !strings.Contains(rec.Body.String(), `"canRestart":true`) {
		t.Fatalf("注入 Restarter 后 canRestart 应为 true: %s", rec.Body.String())
	}
}
