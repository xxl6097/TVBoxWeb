package live

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestFetchEPGXMLTV 用本地 httptest 提供一份 XMLTV，验证频道匹配、
// 时间解析、正在播出/下一档判定，以及 30 分钟缓存是否生效。
func TestFetchEPGXMLTV(t *testing.T) {
	now := time.Now()
	f := func(d time.Duration) string { return now.Add(d).Format("20060102150405 -0700") }
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="cctv1">
    <display-name>CCTV1 综合</display-name>
  </channel>
  <channel id="cctv5">
    <display-name>CCTV5 体育</display-name>
  </channel>
  <programme start="%s" stop="%s" channel="cctv1">
    <title lang="zh">新闻联播</title><desc lang="zh">当日要闻</desc>
  </programme>
  <programme start="%s" stop="%s" channel="cctv1">
    <title lang="zh">焦点访谈</title>
  </programme>
  <programme start="%s" stop="%s" channel="cctv5">
    <title lang="zh">体育新闻</title>
  </programme>
</tv>`, f(-10*time.Minute), f(20*time.Minute),
		f(20*time.Minute), f(50*time.Minute),
		f(-10*time.Minute), f(20*time.Minute))

	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprint(w, body)
	}))
	defer srv.Close()

	// 频道名带清晰度后缀，应能宽松匹配到 cctv1
	res, err := FetchEPG(srv.URL, "CCTV1 高清")
	if err != nil {
		t.Fatalf("FetchEPG 失败: %v", err)
	}
	if len(res.Programs) != 2 {
		t.Fatalf("节目数期望 2，实际 %d", len(res.Programs))
	}
	if res.Now == nil || res.Now.Title != "新闻联播" {
		t.Fatalf("正在播出判定错误: %+v", res.Now)
	}
	if res.Next == nil || res.Next.Title != "焦点访谈" {
		t.Fatalf("下一档判定错误: %+v", res.Next)
	}
	if res.Now.Start <= 0 || res.Now.Stop <= res.Now.Start {
		t.Fatalf("XMLTV 时间解析错误: %+v", res.Now)
	}

	// 第二次请求应命中内存缓存，不再访问源站
	if _, err := FetchEPG(srv.URL, "CCTV1"); err != nil {
		t.Fatalf("缓存读取失败: %v", err)
	}
	if hits != 1 {
		t.Fatalf("EPG 缓存未生效，源站被请求 %d 次", hits)
	}

	// 未配置地址应给出明确错误
	if _, err := FetchEPG("", "CCTV1"); err == nil {
		t.Fatal("空 EPG 地址应返回错误")
	}
}

// TestFetchEPGBriefBatch 验证批量节目单：一次解析匹配多个台名、匹配不到的
// 不报错只是 Has=false、缓存生效、force=true 会绕过缓存。
func TestFetchEPGBriefBatch(t *testing.T) {
	now := time.Now()
	f := func(d time.Duration) string { return now.Add(d).Format("20060102150405 -0700") }
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="cctv1"><display-name>CCTV1 综合</display-name></channel>
  <channel id="cctv5"><display-name>CCTV5 体育</display-name></channel>
  <programme start="%s" stop="%s" channel="cctv1"><title>新闻联播</title></programme>
  <programme start="%s" stop="%s" channel="cctv1"><title>焦点访谈</title></programme>
  <programme start="%s" stop="%s" channel="cctv5"><title>体育新闻</title></programme>
</tv>`, f(-10*time.Minute), f(20*time.Minute),
		f(20*time.Minute), f(50*time.Minute),
		f(-10*time.Minute), f(20*time.Minute))

	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/xml")
		_, _ = fmt.Fprint(w, body)
	}))
	defer srv.Close()

	names := []string{"CCTV1 高清", "CCTV5", "CCTV13 新闻"}
	briefs, err := FetchEPGBriefCtx(context.Background(), srv.URL, names, true)
	if err != nil {
		t.Fatalf("批量节目单失败: %v", err)
	}
	if len(briefs) != len(names) {
		t.Fatalf("返回条数期望 %d，实际 %d", len(names), len(briefs))
	}
	byName := map[string]EpgBrief{}
	for _, b := range briefs {
		byName[b.Name] = b
	}
	if b := byName["CCTV1 高清"]; !b.Has || b.Now == nil || b.Now.Title != "新闻联播" {
		t.Fatalf("CCTV1 正在播出判定错误: %+v", b)
	}
	if b := byName["CCTV1 高清"]; b.Next == nil || b.Next.Title != "焦点访谈" {
		t.Fatalf("CCTV1 下一档判定错误: %+v", b)
	}
	if b := byName["CCTV5"]; !b.Has || b.Now == nil || b.Now.Title != "体育新闻" {
		t.Fatalf("CCTV5 判定错误: %+v", b)
	}
	if b := byName["CCTV13 新闻"]; b.Has || b.Now != nil {
		t.Fatalf("没匹配到的台不应有节目: %+v", b)
	}
	if hits != 1 {
		t.Fatalf("首轮应只请求源站 1 次，实际 %d", hits)
	}

	// 第二次不带 force：命中缓存
	if _, err := FetchEPGBriefCtx(context.Background(), srv.URL, names, false); err != nil {
		t.Fatalf("缓存读取失败: %v", err)
	}
	if hits != 1 {
		t.Fatalf("缓存未生效，源站被请求 %d 次", hits)
	}

	// force=true：强制重新拉
	if _, err := FetchEPGBriefCtx(context.Background(), srv.URL, names, true); err != nil {
		t.Fatalf("强制刷新失败: %v", err)
	}
	if hits != 2 {
		t.Fatalf("force 刷新应重新请求源站，实际 %d 次", hits)
	}

	// 空名单 / 空地址
	if got, err := FetchEPGBriefCtx(context.Background(), srv.URL, nil, false); err != nil || len(got) != 0 {
		t.Fatalf("空名单应返回空列表且不报错: %v %v", got, err)
	}
	if _, err := FetchEPGBriefCtx(context.Background(), "", names, false); err == nil {
		t.Fatal("空 EPG 地址应返回错误")
	}
}
