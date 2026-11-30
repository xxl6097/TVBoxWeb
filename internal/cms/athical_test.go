package cms

import (
	"testing"

	"github.com/xxl6097/TVBoxWeb/internal/model"
)

func TestIsAthicalName(t *testing.T) {
	hit := []string{"伦理片", "伦理", "韩国伦理", "日本伦理", "西方伦理", " 伦理片 ", "倫理片", "伦理电影"}
	for _, n := range hit {
		if !IsAthicalName(n) {
			t.Errorf("%q 应判定为伦理片", n)
		}
	}
	miss := []string{"", "   ", "动作片", "韩国", "纪录片", "国产剧"}
	for _, n := range miss {
		if IsAthicalName(n) {
			t.Errorf("%q 不应判定为伦理片", n)
		}
	}
}

func TestFilterCategories(t *testing.T) {
	cats := []model.Category{
		{ID: "", Name: "全部"},
		{ID: "1", Name: "电影"},
		{ID: "8", Name: "伦理片"},
		{ID: "20", Name: "韩国伦理"},
		{ID: "30", Name: "纪录片"},
		// 父分类是伦理片，子分类名字本身不带「伦理」——也必须跟着藏
		{ID: "40", Name: "伦理片合集"},
		{ID: "41", Name: "欧美", PID: "40"},
		// 正常父分类下的子分类不能被误伤
		{ID: "2", Name: "动作片", PID: "1"},
	}

	// ignore=false：原样返回同一份切片
	if got := FilterCategories(cats, false); len(got) != len(cats) {
		t.Fatalf("ignore=false 不应过滤，got %d", len(got))
	}

	got := FilterCategories(cats, true)
	names := map[string]bool{}
	for _, c := range got {
		names[c.Name] = true
	}
	for _, want := range []string{"全部", "电影", "动作片", "纪录片"} {
		if !names[want] {
			t.Errorf("正常分类 %q 被误删", want)
		}
	}
	for _, gone := range []string{"伦理片", "韩国伦理", "伦理片合集", "欧美"} {
		if names[gone] {
			t.Errorf("伦理片分类 %q 没有藏掉", gone)
		}
	}
	if len(got) != 4 {
		t.Errorf("过滤后应为 4 个分类，实际 %d：%+v", len(got), got)
	}
}

func TestFilterVods(t *testing.T) {
	list := []model.Vod{
		{Name: "普通的片子", TypeName: "动作片"},
		{Name: "要藏掉的片子", TypeName: "伦理片"},
		{Name: "韩国伦理片", TypeName: "韩国伦理"},
		{Name: "没写类型的片子"},
	}
	if got := FilterVods(list, false); len(got) != 4 {
		t.Fatalf("ignore=false 不应过滤，got %d", len(got))
	}
	got := FilterVods(list, true)
	if len(got) != 2 {
		t.Fatalf("过滤后应剩 2 条，实际 %d：%+v", len(got), got)
	}
	for _, v := range got {
		if IsAthicalName(v.TypeName) {
			t.Errorf("伦理片条目 %q（%q）没被过滤", v.Name, v.TypeName)
		}
	}
}

func TestIsAthicalTid(t *testing.T) {
	cats := []model.Category{
		{ID: "", Name: "全部"},
		{ID: "1", Name: "电影"},
		{ID: "8", Name: "伦理片"},
		{ID: "9", Name: "韩国", PID: "8"},
		{ID: "10", Name: "动作片", PID: "1"},
	}
	cases := []struct {
		tid  string
		want bool
	}{
		{"", false},
		{"1", false},
		{"10", false},
		{"999", false},
		{"8", true},
		{"9", true}, // 父分类是伦理片
	}
	for _, c := range cases {
		if got := IsAthicalTid(cats, c.tid); got != c.want {
			t.Errorf("IsAthicalTid(%q) = %v，期望 %v", c.tid, got, c.want)
		}
	}

	// pid 成环时不能死循环
	loop := []model.Category{
		{ID: "a", Name: "甲", PID: "b"},
		{ID: "b", Name: "乙", PID: "a"},
	}
	if IsAthicalTid(loop, "a") {
		t.Error("成环的分类不应被判定为伦理片")
	}
}
