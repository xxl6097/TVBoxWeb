package api

import (
	"encoding/json"
	"testing"
)

// 线上回归：/api/live/epg/batch 返回的 EpgBrief 里 Now/Next 是可能为 nil 的指针，
// writeJSON 的 normalize 递归到 nil 指针时直接对 nil 取 reflect.TypeOf(...)，
// 于是整个接口 500（PANIC invalid memory address or nil pointer dereference）。
// 单频道 /api/live/epg 同样会踩到，只是一直没人配上 EPG 地址试。
func TestNormalizeNilPointerField(t *testing.T) {
	type child struct {
		Title string `json:"title"`
	}
	type sample struct {
		Name string `json:"name"`
		Now  *child `json:"now"`
		Next *child `json:"next"`
	}

	in := []sample{
		{Name: "有节目", Now: &child{Title: "新闻联播"}, Next: &child{Title: "焦点访谈"}},
		{Name: "没节目"},
	}

	out := normalize(in)
	if out == nil {
		t.Fatal("normalize 不应返回 nil")
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	var got []sample
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("反序列化失败: %v (%s)", err, b)
	}
	if len(got) != 2 {
		t.Fatalf("条数期望 2，实际 %d", len(got))
	}
	if got[0].Now == nil || got[0].Now.Title != "新闻联播" {
		t.Fatalf("有节目的行被改坏了: %+v", got[0])
	}
	if got[1].Now != nil || got[1].Next != nil {
		t.Fatalf("nil 指针应保持为 null: %+v", got[1])
	}
}

// map 里值为 nil 时不能丢键（SetMapIndex 传零值等于删键）。
func TestNormalizeKeepsNilMapValue(t *testing.T) {
	in := map[string]any{
		"a": "x",
		"b": nil,
	}
	out := normalize(in)
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("类型不对: %T", out)
	}
	if _, has := m["b"]; !has {
		t.Fatalf("nil 值对应的键丢了: %#v", m)
	}
	if m["a"] != "x" {
		t.Fatalf("正常值被改坏: %#v", m)
	}
}
