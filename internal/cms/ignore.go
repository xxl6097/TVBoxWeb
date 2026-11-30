// 订阅 JSON 根部 ignoreAthical 对应的分类屏蔽。
//
// 订阅里给的是一个关键字数组，例如：
//
//	"ignoreAthical": ["伦理片", "港台三级", "两性课堂"]
//
// 判断只看分类名 / 类型名（不依赖分类 id —— 每个站的 id 都不一样）：
// 名字里包含任意一个关键字（忽略大小写与首尾空格）就算命中。
// 用「包含」而不是「相等」，是因为站源常见「伦理片」「韩国伦理片」「港台三级片」
// 这类带前后缀的写法，用户只写关键词就能一并覆盖。
//
// 需要过滤的位置（都在 api 层串联）：
//   - /api/categories  分类列表（首页分类导航、点播页分类胶囊）
//   - /api/vod         分类下的影片 / 「全部」列表
//   - /api/search      搜索结果 + 拼音联想
//   - /api/suggest     下拉联想
//   - /api/feed        首页「最近更新」
package cms

import (
	"strings"

	"github.com/xxl6097/TVBoxWeb/internal/model"
)

// IsIgnoredName 判断分类名 / 类型名是否命中屏蔽词表（空词表 = 不过滤）。
func IsIgnoredName(name string, words []string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" || len(words) == 0 {
		return false
	}
	for _, w := range words {
		k := strings.ToLower(strings.TrimSpace(w))
		if k != "" && strings.Contains(n, k) {
			return true
		}
	}
	return false
}

// FilterCategories 摘掉被屏蔽的分类（词表为空时原样返回，不做无谓拷贝）。
//
// 父分类被屏蔽时子分类也要一起屏蔽：有的站把「韩国 / 日本」挂在「伦理片」下面，
// 只按名字过滤的话子分类会漏出来。
func FilterCategories(cats []model.Category, words []string) []model.Category {
	if len(words) == 0 {
		return cats
	}
	hidden := make(map[string]bool, len(cats))
	for _, c := range cats {
		// ID 为空的是「全部」伪分类，永远保留
		if c.ID != "" && IsIgnoredName(c.Name, words) {
			hidden[c.ID] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, c := range cats {
			if c.ID == "" || c.PID == "" || hidden[c.ID] {
				continue
			}
			if hidden[c.PID] {
				hidden[c.ID] = true
				changed = true
			}
		}
	}
	out := make([]model.Category, 0, len(cats))
	for _, c := range cats {
		if hidden[c.ID] {
			continue
		}
		out = append(out, c)
	}
	return out
}

// FilterVods 摘掉类型名命中屏蔽词的影片（列表 / 搜索 / 首页更新通用）。
func FilterVods(list []model.Vod, words []string) []model.Vod {
	if len(words) == 0 {
		return list
	}
	out := make([]model.Vod, 0, len(list))
	for _, v := range list {
		if IsIgnoredName(v.TypeName, words) {
			continue
		}
		out = append(out, v)
	}
	return out
}

// IsIgnoredTid 判断 tid 是否落在被屏蔽的分类下（含「伦理片 → 韩国」这种子分类）。
//
// 给 /api/vod 兜底用：分类已经藏掉了，但如果用户带着旧链接 / 收藏进来，
// 或者站源列表里恰好没带 type_name，只靠 FilterVods 可能漏。
func IsIgnoredTid(cats []model.Category, tid string, words []string) bool {
	if tid == "" || len(words) == 0 {
		return false
	}
	byID := make(map[string]model.Category, len(cats))
	for _, c := range cats {
		if c.ID != "" {
			byID[c.ID] = c
		}
	}
	cur, ok := byID[tid]
	// 沿父分类往上走；限制 8 层，防站源给错 pid 造成环
	for i := 0; ok && i < 8; i++ {
		if IsIgnoredName(cur.Name, words) {
			return true
		}
		if cur.PID == "" {
			return false
		}
		cur, ok = byID[cur.PID]
	}
	return false
}
