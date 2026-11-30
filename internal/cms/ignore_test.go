package cms

import (
	"testing"

	"github.com/xxl6097/TVBoxWeb/internal/model"
)

func TestIsIgnoredName(t *testing.T) {
	words := []string{"伦理片", "港台三级", "两性课堂"}

	hit := []string{
		"伦理片", "韩国伦理片", " 伦理片 ", "港台三级", "港台三级片", "两性课堂",
		"两性课堂 第2季", // 包含即可
	}
	for _, n := range hit {
		if !IsIgnoredName(n, words) {
			t.Errorf("%q 应命中屏蔽词表", n)
		}
	}
	miss := []string{"", "   ", "动作片", "纪录片", "韩国", "三级考试"}
	for _, n := range miss {
		if IsIgnoredName(n, words) {
			t.Errorf("%q 不应命中屏蔽词表", n)
		}
	}

	// 空词表 / 空关键字不屏蔽任何东西
	if IsIgnoredName("伦理片", nil) {
		t.Error("空词表不应屏蔽")
	}
	if IsIgnoredName("伦理片", []string{"", "  "}) {
		t.Error("空关键字不应屏蔽")
	}
	// 英文关键字忽略大小写
	if !IsIgnoredName("Adult Movies", []string{"adult"}) {
		t.Error("英文关键字应忽略大小写")
	}
}

func TestFilterCategories(t *testing.T) {
	words := []string{"伦理片", "港台三级"}
	cats := []model.Category{
		{ID: "", Name: "全部"},
		{ID: "1", Name: "电影"},
		{ID: "8", Name: "伦理片"},
		{ID: "20", Name: "港台三级"},
		{ID: "30", Name: "纪录片"},
		// 父分类命中屏蔽词，子分类名字本身不带关键字——也必须跟着藏
		{ID: "40", Name: "伦理片合集"},
		{ID: "41", Name: "欧美", PID: "40"},
		// 正常父分类下的子分类不能被误伤
		{ID: "2", Name: "动作片", PID: "1"},
	}

	// 空词表：原样返回同一份切片
	if got := FilterCategories(cats, nil); len(got) != len(cats) {
		t.Fatalf("空词表不应过滤，got %d", len(got))
	}

	got := FilterCategories(cats, words)
	names := map[string]bool{}
	for _, c := range got {
		names[c.Name] = true
	}
	for _, want := range []string{"全部", "电影", "动作片", "纪录片"} {
		if !names[want] {
			t.Errorf("正常分类 %q 被误删", want)
		}
	}
	for _, gone := range []string{"伦理片", "港台三级", "伦理片合集", "欧美"} {
		if names[gone] {
			t.Errorf("被屏蔽分类 %q 没有藏掉", gone)
		}
	}
	if len(got) != 4 {
		t.Errorf("过滤后应为 4 个分类，实际 %d：%+v", len(got), got)
	}
}

func TestFilterVods(t *testing.T) {
	words := []string{"伦理片", "港台三级"}
	list := []model.Vod{
		{Name: "普通的片子", TypeName: "动作片"},
		{Name: "要藏掉的片子", TypeName: "伦理片"},
		{Name: "港台老片", TypeName: "港台三级"},
		{Name: "没写类型的片子"},
	}
	if got := FilterVods(list, nil); len(got) != 4 {
		t.Fatalf("空词表不应过滤，got %d", len(got))
	}
	got := FilterVods(list, words)
	if len(got) != 2 {
		t.Fatalf("过滤后应剩 2 条，实际 %d：%+v", len(got), got)
	}
	for _, v := range got {
		if IsIgnoredName(v.TypeName, words) {
			t.Errorf("被屏蔽条目 %q（%q）没被过滤", v.Name, v.TypeName)
		}
	}
}

func TestIsIgnoredTid(t *testing.T) {
	words := []string{"伦理片"}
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
		{"9", true}, // 父分类被屏蔽
	}
	for _, c := range cases {
		if got := IsIgnoredTid(cats, c.tid, words); got != c.want {
			t.Errorf("IsIgnoredTid(%q) = %v，期望 %v", c.tid, got, c.want)
		}
	}

	// 空词表不拦截任何 tid
	if IsIgnoredTid(cats, "8", nil) {
		t.Error("空词表不应拦截 tid")
	}

	// pid 成环时不能死循环
	loop := []model.Category{
		{ID: "a", Name: "甲", PID: "b"},
		{ID: "b", Name: "乙", PID: "a"},
	}
	if IsIgnoredTid(loop, "a", words) {
		t.Error("成环的分类不应被判定为屏蔽")
	}
}
