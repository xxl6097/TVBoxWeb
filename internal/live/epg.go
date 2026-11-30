// Package live 的 EPG 节目单支持：拉取 XMLTV（xmltv.dtd 常见格式）、按频道名匹配、内存缓存。
package live

import (
	"context"
	"encoding/xml"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xxl6097/TVBoxWeb/internal/httpc"
)

// EpgProgram 一条节目单记录，时间统一为毫秒时间戳。
type EpgProgram struct {
	Start int64  `json:"start"`
	Stop  int64  `json:"stop"`
	Title string `json:"title"`
	Desc  string `json:"desc"`
}

// EpgResult 某频道的节目单（含正在播出与下一档）。
type EpgResult struct {
	Channel  string       `json:"channel"`
	Programs []EpgProgram `json:"programs"`
	Now      *EpgProgram  `json:"now"`
	Next     *EpgProgram  `json:"next"`
}

// xmltv 只取需要的字段，忽略其余扩展属性。
type xmltv struct {
	Channels []struct {
		ID    string   `xml:"id,attr"`
		Names []string `xml:"display-name"`
	} `xml:"channel"`
	Programmes []struct {
		Start   string `xml:"start,attr"`
		Stop    string `xml:"stop,attr"`
		Channel string `xml:"channel,attr"`
		Title   string `xml:"title"`
		Desc    string `xml:"desc"`
	} `xml:"programme"`
}

type epgCacheItem struct {
	at   time.Time
	body string
}

var (
	epgMu    sync.Mutex
	epgCache = map[string]epgCacheItem{}
)

const epgTTL = 30 * time.Minute

// FetchEPG 拉取并解析节目单，按频道名做宽松匹配（忽略大小写、空格、常见清晰度后缀）。
func FetchEPG(epgURL, channel string) (EpgResult, error) {
	return FetchEPGCtx(context.Background(), epgURL, channel)
}

// FetchEPGCtx 与 FetchEPG 相同，ctx 可取消（命中缓存时不发请求）。
func FetchEPGCtx(ctx context.Context, epgURL, channel string) (EpgResult, error) {
	out := EpgResult{Channel: channel, Programs: []EpgProgram{}}
	if strings.TrimSpace(epgURL) == "" {
		return out, fmt.Errorf("尚未配置 EPG 节目单地址")
	}
	if strings.TrimSpace(channel) == "" {
		return out, fmt.Errorf("缺少频道名称")
	}

	body, err := fetchEPGBody(ctx, epgURL)
	if err != nil {
		return out, err
	}
	var tv xmltv
	if err := xml.Unmarshal([]byte(strings.TrimSpace(body)), &tv); err != nil {
		return out, fmt.Errorf("EPG 格式无法解析（请使用 XMLTV 格式）：%v", err)
	}

	// 频道名 → channel id：优先用 display-name 匹配，其次用 id 本身匹配。
	key := normalizeChannel(channel)
	ids := map[string]bool{}
	for _, c := range tv.Channels {
		if channelMatch(normalizeChannel(c.ID), key) {
			ids[c.ID] = true
		}
		for _, n := range c.Names {
			if channelMatch(normalizeChannel(n), key) {
				ids[c.ID] = true
			}
		}
	}

	now := time.Now().UnixMilli()
	for _, p := range tv.Programmes {
		if len(ids) > 0 {
			if !ids[p.Channel] {
				continue
			}
		} else if !channelMatch(normalizeChannel(p.Channel), key) {
			continue
		}
		st := parseEPGTime(p.Start)
		if st == 0 {
			continue
		}
		out.Programs = append(out.Programs, EpgProgram{
			Start: st,
			Stop:  parseEPGTime(p.Stop),
			Title: strings.TrimSpace(p.Title),
			Desc:  strings.TrimSpace(p.Desc),
		})
	}
	sort.Slice(out.Programs, func(i, j int) bool { return out.Programs[i].Start < out.Programs[j].Start })

	for i := range out.Programs {
		p := &out.Programs[i]
		if out.Now == nil && p.Start <= now && (p.Stop == 0 || p.Stop > now) {
			out.Now = p
		}
		if out.Next == nil && p.Start > now {
			out.Next = p
		}
	}
	return out, nil
}

// EpgBrief 批量查询用的精简节目信息：只回「正在播出 / 接下来」。
//
// 直播页的抽屉里每个频道都要显示一行「现在播什么」，如果按频道逐个调
// /api/live/epg，一屏几十个频道就是几十次请求；这里一次解析整份 XMLTV、
// 批量匹配，返回体也只有一个 now/next。
type EpgBrief struct {
	Name string      `json:"name"`
	Has  bool        `json:"has"`
	Now  *EpgProgram `json:"now"`
	Next *EpgProgram `json:"next"`
}

// FetchEPGBriefCtx 一次解析、批量匹配多个频道名。
// 匹配不到节目的频道 Has=false（前端就只显示台名，不显示节目行）。
// force=true 时先丢弃该地址的缓存，强制重新下载（给「刷新节目单」用）。
func FetchEPGBriefCtx(ctx context.Context, epgURL string, names []string, force bool) ([]EpgBrief, error) {
	out := make([]EpgBrief, 0, len(names))
	if strings.TrimSpace(epgURL) == "" {
		return out, fmt.Errorf("尚未配置 EPG 节目单地址")
	}
	if len(names) == 0 {
		return out, nil
	}
	if force {
		epgMu.Lock()
		delete(epgCache, epgURL)
		epgMu.Unlock()
	}
	body, err := fetchEPGBody(ctx, epgURL)
	if err != nil {
		return out, err
	}
	var tv xmltv
	if err := xml.Unmarshal([]byte(strings.TrimSpace(body)), &tv); err != nil {
		return out, fmt.Errorf("EPG 格式无法解析（请使用 XMLTV 格式）：%v", err)
	}

	// channel id → 该频道的节目（按开始时间排序，now/next 才有意义）
	byID := map[string][]EpgProgram{}
	for _, p := range tv.Programmes {
		st := parseEPGTime(p.Start)
		if st == 0 {
			continue
		}
		byID[p.Channel] = append(byID[p.Channel], EpgProgram{
			Start: st,
			Stop:  parseEPGTime(p.Stop),
			Title: strings.TrimSpace(p.Title),
			Desc:  strings.TrimSpace(p.Desc),
		})
	}
	for id := range byID {
		progs := byID[id]
		sort.Slice(progs, func(i, j int) bool { return progs[i].Start < progs[j].Start })
		byID[id] = progs
	}

	// 归一化后的台名 / id → channel id 列表
	idsByName := map[string][]string{}
	addName := func(key, id string) {
		if key == "" {
			return
		}
		for _, v := range idsByName[key] {
			if v == id {
				return
			}
		}
		idsByName[key] = append(idsByName[key], id)
	}
	for _, c := range tv.Channels {
		addName(normalizeChannel(c.ID), c.ID)
		for _, n := range c.Names {
			addName(normalizeChannel(n), c.ID)
		}
	}

	now := time.Now().UnixMilli()
	for _, name := range names {
		b := EpgBrief{Name: name}
		key := normalizeChannel(name)
		ids := idsByName[key]
		if len(ids) == 0 {
			// 精确匹配不到再做包含匹配（源里的台名常带「高清」「超清」后缀，
			// normalizeChannel 已去掉常见后缀，但还会有「CCTV1 综合」这种差异）
			for k, v := range idsByName {
				if channelMatch(k, key) {
					ids = append(ids, v...)
					if len(ids) > 8 {
						break
					}
				}
			}
		}
		var progs []EpgProgram
		for _, id := range ids {
			progs = append(progs, byID[id]...)
		}
		if len(progs) == 0 {
			out = append(out, b)
			continue
		}
		sort.Slice(progs, func(i, j int) bool { return progs[i].Start < progs[j].Start })
		for i := range progs {
			p := &progs[i]
			if b.Now == nil && p.Start <= now && (p.Stop == 0 || p.Stop > now) {
				b.Now = p
			}
			if b.Next == nil && p.Start > now {
				b.Next = p
			}
		}
		b.Has = b.Now != nil
		out = append(out, b)
	}
	return out, nil
}

// fetchEPGBody 同一地址 30 分钟内复用，避免每次切台都重新下载整份 EPG。
func fetchEPGBody(ctx context.Context, u string) (string, error) {
	epgMu.Lock()
	if c, ok := epgCache[u]; ok && time.Since(c.at) < epgTTL {
		body := c.body
		epgMu.Unlock()
		return body, nil
	}
	epgMu.Unlock()

	body, err := httpc.TextCtx(ctx, u, nil, 20*time.Second)
	if err != nil {
		return "", err
	}
	epgMu.Lock()
	epgCache[u] = epgCacheItem{at: time.Now(), body: body}
	epgMu.Unlock()
	return body, nil
}

// parseEPGTime 兼容 XMLTV 常见的几种时间写法。
func parseEPGTime(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	layouts := []string{
		"20060102150405 -0700",
		"20060102150405",
		"2006-01-02T15:04:05-07:00",
		"2006-01-02 15:04:05",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func normalizeChannel(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer(" ", "", "-", "", "_", "", "：", "", ":", "").Replace(s)
	for _, suf := range []string{"超高清", "高清", "标清", "fhd", "1080p", "720p", "4k", "hd"} {
		s = strings.TrimSuffix(s, suf)
	}
	return s
}

// channelMatch 台名宽松匹配。
//
// 允许「CCTV1 高清」对上「CCTV1 综合」这种带节目类型后缀的情况，但数字边界
// 必须守住：原来用 strings.Contains，`CCTV1` 会把 `CCTV13`、`CCTV15` 一起命中，
// 批量匹配时这些台会显示成同一个频道的节目单。所以改成「前缀匹配 + 前缀后面
// 不能紧接数字」。
func channelMatch(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	if !strings.HasPrefix(long, short) {
		return false
	}
	c := long[len(short)]
	return c < '0' || c > '9'
}
