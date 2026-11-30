// 订阅 JSON 根部 ignoreAthical 开关对应的「伦理片」过滤。
//
// 点播站源（苹果CMS 系）里的伦理片分类名字不统一：有的叫「伦理片」，有的叫
// 「伦理」，还有「韩国伦理 / 日本伦理 / 西方伦理」这种按地区拆开的写法。判断只看
// 名字（不依赖分类 id —— 每个站的 id 都不一样），简体「伦理」和繁体「倫理」都算。
//
// 需要过滤的位置（都在 api 层串联）：
//   - /api/categories  分类列表（首页分类导航、点播页分类胶囊）
//   - /api/vod         分类下的影片 / 「全部」列表
//   - /api/search      搜索结果 + 拼音联想
//   - /api/feed        首页「最近更新」
package cms

import (
	"strings"

	"github.com/xxl6097/TVBoxWeb/internal/model"
)

// IsAthicalName 判断分类名 / 类型名是不是伦理片。
func IsAthicalName(name string) bool {
	n := strings.TrimSpace(name)
	if n == "" {
		return false
	}
	return strings.Contains(n, "伦理") || strings.Contains(n, "倫理")
}

// FilterCategories 摘掉伦理片分类（ignore=false 时原样返回，不做无谓拷贝）。
//
// 父分类被藏掉时子分类也要一起藏：有的站把「韩国 / 日本」挂在「伦理片」下面，
// 只按名字过滤的话子分类会漏出来。
func FilterCategories(cats []model.Category, ignore bool) []model.Category {
	if !ignore {
		return cats
	}
	hidden := make(map[string]bool, len(cats))
	for _, c := range cats {
		// ID 为空的是「全部」伪分类，永远保留
		if c.ID != "" && IsAthicalName(c.Name) {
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

// FilterVods 摘掉类型名属于伦理片的影片（列表 / 搜索 / 首页更新通用）。
func FilterVods(list []model.Vod, ignore bool) []model.Vod {
	if !ignore {
		return list
	}
	out := make([]model.Vod, 0, len(list))
	for _, v := range list {
		if IsAthicalName(v.TypeName) {
			continue
		}
		out = append(out, v)
	}
	return out
}

// IsAthicalTid 判断 tid 是否落在伦理片分类下（含「伦理片 → 韩国」这种子分类）。
//
// 给 /api/vod 兜底用：分类已经藏掉了，但如果用户带着旧链接 / 收藏进来，
// 或者站源列表里恰好没带 type_name，只靠 FilterVods 可能漏。
func IsAthicalTid(cats []model.Category, tid string) bool {
	if tid == "" {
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
		if IsAthicalName(cur.Name) {
			return true
		}
		if cur.PID == "" {
			return false
		}
		cur, ok = byID[cur.PID]
	}
	return false
}
