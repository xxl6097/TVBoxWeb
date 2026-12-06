package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/xxl6097/TVBoxWeb/internal/model"
)

// initTemp 把 store 指向一个临时文件，避免测试互相污染真实数据。
func initTemp(t *testing.T) {
	t.Helper()
	if err := Init(filepath.Join(t.TempDir(), "store.json")); err != nil {
		t.Fatal(err)
	}
}

func TestAtomicWriteAndBackup(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "store.json")
	if err := atomicWrite(dst, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dst)
	if err != nil || string(b) != `{"a":1}` {
		t.Fatalf("首次写入内容不符: %q, err=%v", b, err)
	}
	if err := atomicWrite(dst, []byte(`{"a":2}`)); err != nil {
		t.Fatal(err)
	}
	bak, err := os.ReadFile(dst + ".bak")
	if err != nil || string(bak) != `{"a":1}` {
		t.Fatalf("覆盖前应保留上一版备份: %q, err=%v", bak, err)
	}
	// 不应残留临时文件
	files, _ := filepath.Glob(filepath.Join(dir, ".store-*.tmp"))
	if len(files) != 0 {
		t.Fatalf("原子写后残留临时文件: %v", files)
	}
	if st, err := os.Stat(dst); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("数据文件权限应为 0600, got %v, err=%v", st, err)
	}
}

// 老版本数据文件里 ignoreAthical 是布尔值（v1.14.3），换成字符串数组后
// 必须还能读出来 —— 否则整个 store.json 解析失败，服务启动就挂了。
func TestInitLoadsLegacyIgnoreAthicalBool(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "store.json")
	if err := os.WriteFile(path, []byte(`{"ignoreAthical":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Init(path); err != nil {
		t.Fatalf("老数据文件的布尔写法应能读: %v", err)
	}
	words := IgnoreWords()
	if len(words) == 0 {
		t.Fatal("老写法 true 应转成默认词表")
	}
}

func TestIgnoreWordsPersistAndClean(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "store.json")
	if err := Init(path); err != nil {
		t.Fatal(err)
	}
	// 去空白、去重
	SetIgnoreWords([]string{" 伦理片 ", "", "港台三级", "伦理片"})
	want := []string{"伦理片", "港台三级"}
	got := IgnoreWords()
	if !slices.Equal(got, want) {
		t.Fatalf("清洗后词表期望 %v，实际 %v", want, got)
	}
	// 重新读盘：数组写法要能落盘再读回
	if err := Init(path); err != nil {
		t.Fatal(err)
	}
	if got := IgnoreWords(); !slices.Equal(got, want) {
		t.Fatalf("重读后词表期望 %v，实际 %v", want, got)
	}
	// 返回的是副本：外部修改不能污染内部状态
	got[0] = "被改了"
	if IgnoreWords()[0] != "伦理片" {
		t.Fatal("IgnoreWords 应返回副本")
	}
}

// 库级默认屏蔽词与订阅 ignoreAthical 必须取并集：
// 订阅没写词表时默认词仍生效，订阅写了就在默认词基础上追加。
func TestDefaultIgnoreWordsMerge(t *testing.T) {
	if err := Init(filepath.Join(t.TempDir(), "store.json")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		SetDefaultIgnoreWords(nil)
		SetIgnoreWords(nil)
	})

	SetDefaultIgnoreWords([]string{"伦理片", "港台三级", " 伦理片 "})
	SetIgnoreWords([]string{"韩国伦理", "伦理片"})
	want := []string{"伦理片", "港台三级", "韩国伦理"}
	if got := IgnoreWords(); !slices.Equal(got, want) {
		t.Fatalf("默认词与订阅词应合并去重，期望 %v，实际 %v", want, got)
	}

	// 订阅没有词表时，默认词仍然生效
	SetIgnoreWords(nil)
	if got := IgnoreWords(); !slices.Equal(got, []string{"伦理片", "港台三级"}) {
		t.Fatalf("订阅无词表时默认词应继续生效，实际 %v", got)
	}
}

func TestInitRecoversFromCorruptFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "store.json")
	if err := os.WriteFile(p, []byte(`{"broken":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p+".bak", []byte(`{"epgUrl":"https://backup.example.com/e.xml"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Init(p); err != nil {
		t.Fatalf("损坏的主文件应能从 .bak 自动恢复: %v", err)
	}
	if got := EpgURL(); got != "https://backup.example.com/e.xml" {
		t.Fatalf("恢复后数据不符: %q", got)
	}
}

func TestSnapshotRestoreReset(t *testing.T) {
	dir := t.TempDir()
	if err := Init(filepath.Join(dir, "store.json")); err != nil {
		t.Fatal(err)
	}
	SetEpgURL("https://epg.example.com/a.xml")
	snap, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(snap), "epg.example.com") {
		t.Fatal("备份应包含刚写入的 EPG 地址")
	}

	Reset()
	after, _ := Snapshot()
	if strings.Contains(string(after), "epg.example.com") {
		t.Fatal("恢复出厂后旧数据应被清空")
	}
	if err := Restore(snap); err != nil {
		t.Fatal(err)
	}
	if got := EpgURL(); got != "https://epg.example.com/a.xml" {
		t.Fatalf("导入备份后数据不符: %q", got)
	}
	if err := Restore([]byte("not json")); err == nil {
		t.Fatal("非法备份文件应被拒绝")
	}
	if err := Restore([]byte("{}")); err == nil {
		t.Fatal("空对象不能当成备份导入，否则会清空整站数据")
	}
	if err := Restore([]byte(`{"foo":"bar"}`)); err == nil {
		t.Fatal("不含任何已知字段的 JSON 应被拒绝")
	}
}

func TestSnapshotRedacted(t *testing.T) {
	initTemp(t)
	SaveWebdavSource(model.WebdavSource{
		ID: "wd1", Name: "NAS", URL: "https://dav.example.com",
		User: "u", Pass: "super-secret", Root: "/",
	})
	full, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(full), "super-secret") {
		t.Fatal("完整备份应包含网盘密码")
	}
	redacted, err := SnapshotRedacted()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(redacted), "super-secret") {
		t.Fatal("脱敏备份不能包含网盘密码")
	}
	if !strings.Contains(string(redacted), "******") {
		t.Fatal("脱敏备份应保留密码掩码占位")
	}
	// 脱敏只影响导出副本，内存中的数据不能被改掉
	if src := WebdavSource("wd1"); src == nil || src.Pass != "super-secret" {
		t.Fatal("导出脱敏不应修改原数据")
	}
	// 恢复脱敏备份时，掩码应转成空密码，等待用户重新填写
	if err := Restore(redacted); err != nil {
		t.Fatal(err)
	}
	src := WebdavSource("wd1")
	if src == nil {
		t.Fatal("恢复脱敏备份后网盘源丢失")
	}
	if src.Pass != "" {
		t.Fatalf("恢复脱敏备份后密码应为空，实际 %q", src.Pass)
	}
}

func TestPrivacyAgreeRevoke(t *testing.T) {
	initTemp(t)
	if PrivacyAgreed() {
		t.Fatal("初始状态应为未同意")
	}
	SetPrivacyAgreed(true)
	if !PrivacyAgreed() {
		t.Fatal("应记录为已同意")
	}
	SetPrivacyAgreed(false)
	if PrivacyAgreed() {
		t.Fatal("撤回后应恢复未同意")
	}
}

func TestConcurrentFlushDoesNotCorrupt(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "store.json")
	if err := Init(p); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			SetEpgURL(fmt.Sprintf("https://e%d.example.com/e.xml", n))
		}(i)
	}
	wg.Wait()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var d Data
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatalf("并发落盘后 store.json 损坏: %v", err)
	}
}

// ---------- 历史索引 ----------

// verifyIndexes 校验索引与切片完全一致（测试内部使用，调用方须持锁）。
func verifyIndexes(t *testing.T) {
	t.Helper()
	mu.RLock()
	defer mu.RUnlock()
	if len(histIdx) != len(data.Hist) {
		t.Fatalf("点播历史索引条目 %d != 切片长度 %d", len(histIdx), len(data.Hist))
	}
	for k, i := range histIdx {
		if i < 0 || i >= len(data.Hist) {
			t.Fatalf("点播历史索引 %q 下标越界: %d", k, i)
		}
		if histKey(data.Hist[i].SiteKey, data.Hist[i].VodID) != k {
			t.Fatalf("点播历史索引 %q 指向了别的记录 %q", k, histKey(data.Hist[i].SiteKey, data.Hist[i].VodID))
		}
	}
	if len(wdIdx) != len(data.WdHist) {
		t.Fatalf("网盘历史索引条目 %d != 切片长度 %d", len(wdIdx), len(data.WdHist))
	}
	for k, i := range wdIdx {
		if i < 0 || i >= len(data.WdHist) {
			t.Fatalf("网盘历史索引 %q 下标越界: %d", k, i)
		}
		if wdKey(data.WdHist[i].SrcID, data.WdHist[i].VodName) != k {
			t.Fatalf("网盘历史索引 %q 指向了别的记录 %q", k, wdKey(data.WdHist[i].SrcID, data.WdHist[i].VodName))
		}
	}
}

func TestHistoryIndexStaysConsistent(t *testing.T) {
	initTemp(t)
	ClearHistory()

	// 反复覆盖同一部片：索引必须始终只有一条
	for i := 0; i < 6; i++ {
		UpdateHistoryPos(HistItem{SiteKey: "s1", VodID: "v1", Name: "片名", EpIndex: i, Pos: int64(i)})
		verifyIndexes(t)
	}
	if got := len(History()); got != 1 {
		t.Fatalf("同一部片应只有 1 条历史，实际 %d 条", got)
	}

	// 多部片：索引命中的位置必须能取到正确记录
	for _, id := range []string{"v2", "v3", "v4"} {
		UpdateHistoryPos(HistItem{SiteKey: "s1", VodID: id, Name: id})
	}
	verifyIndexes(t)
	for _, id := range []string{"v1", "v2", "v3", "v4"} {
		h, ok := FindHistory("s1", id)
		if !ok {
			t.Fatalf("FindHistory 没找到 %s", id)
		}
		if h.VodID != id {
			t.Fatalf("FindHistory(%s) 返回了 %s", id, h.VodID)
		}
	}
	if _, ok := FindHistory("s1", "不存在"); ok {
		t.Fatal("不存在的影片不应命中")
	}

	// 删除中间一条后索引不能错位
	RemoveHistory(HistItem{SiteKey: "s1", VodID: "v2"})
	verifyIndexes(t)
	if _, ok := FindHistory("s1", "v2"); ok {
		t.Fatal("已删除的记录仍能命中")
	}
	if h, ok := FindHistory("s1", "v3"); !ok || h.VodID != "v3" {
		t.Fatal("删除后索引错位，v3 查不到了")
	}

	// 历史上限 40 条
	for i := 0; i < 60; i++ {
		PushHistory(HistItem{SiteKey: "s2", VodID: "p" + itoa(i), Name: "批量"})
	}
	if n := len(History()); n > 40 {
		t.Fatalf("历史应被限制在 40 条，实际 %d", n)
	}
	verifyIndexes(t)
}

func TestWdHistoryIndexStaysConsistent(t *testing.T) {
	initTemp(t)
	ClearWdHistory()

	for i := 0; i < 30; i++ {
		UpdateWdHistory(model.WdHistory{SrcID: "nas", VodName: "片" + itoa(i), Pos: int64(i)})
	}
	verifyIndexes(t)

	// 同一部片更新 5 次，不应产生重复记录
	for i := 0; i < 5; i++ {
		UpdateWdHistory(model.WdHistory{SrcID: "nas", VodName: "片7", Pos: int64(100 + i)})
		verifyIndexes(t)
	}
	if n := len(WdHistory()); n != 30 {
		t.Fatalf("更新不应新增记录，实际 %d 条", n)
	}
	h, ok := FindWdHistory("nas", "片7")
	if !ok || h.Pos != 104 {
		t.Fatalf("FindWdHistory 没拿到最新进度：%+v ok=%v", h, ok)
	}

	RemoveWdHistory(model.WdHistory{SrcID: "nas", VodName: "片7"})
	verifyIndexes(t)
	if _, ok := FindWdHistory("nas", "片7"); ok {
		t.Fatal("删除后仍能命中")
	}

	// 并发写入后索引仍需一致
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			UpdateWdHistory(model.WdHistory{SrcID: "nas", VodName: "并发" + itoa(n%4), Pos: int64(n)})
			UpdateHistoryPos(HistItem{SiteKey: "s", VodID: "c" + itoa(n%4), Pos: int64(n)})
		}(i)
	}
	wg.Wait()
	verifyIndexes(t)
}

// 片头片尾跳过必须按剧隔离：这是用户明确提的需求 ——
// 不同剧的片头长度差很多，一套全局值套所有剧必然错位。
func TestSkipCfgIsolatedPerVod(t *testing.T) {
	initTemp(t)

	// 全局默认设成 60/90，作为新剧的初始值
	SetIntroSkipSec(60)
	SetOutroSkipSec(90)

	// 还没单独设置过：拿到全局默认，且 own=false
	cfg, own := FindSkipCfg("siteA", "vod1")
	if own || cfg.Intro != 60 || cfg.Outro != 90 {
		t.Fatalf("未单独设置时应回落到全局默认，got %+v own=%v", cfg, own)
	}

	// 给剧 A 设成 15/30
	SetSkipCfg("siteA", "vod1", 15, 30)
	cfg, own = FindSkipCfg("siteA", "vod1")
	if !own || cfg.Intro != 15 || cfg.Outro != 30 {
		t.Fatalf("剧 A 应拿到自己的设置，got %+v own=%v", cfg, own)
	}

	// 剧 B 不受影响，仍是全局默认
	cfgB, ownB := FindSkipCfg("siteA", "vod2")
	if ownB || cfgB.Intro != 60 || cfgB.Outro != 90 {
		t.Fatalf("剧 B 不该被剧 A 的设置影响，got %+v own=%v", cfgB, ownB)
	}

	// 全局值本身没被按剧写入改掉
	if IntroSkipSec() != 60 || OutroSkipSec() != 90 {
		t.Fatalf("按剧写入不应改全局值，got %d/%d", IntroSkipSec(), OutroSkipSec())
	}

	// 同 siteKey 不同 vodId、同 vodId 不同 siteKey 都算不同剧
	SetSkipCfg("siteB", "vod1", 5, 8)
	c1, _ := FindSkipCfg("siteA", "vod1")
	c2, _ := FindSkipCfg("siteB", "vod1")
	if c1.Intro != 15 || c2.Intro != 5 {
		t.Fatalf("key 必须包含 siteKey 与 vodId，got A=%d B=%d", c1.Intro, c2.Intro)
	}
}

func TestSkipCfgFallbackOnZero(t *testing.T) {
	initTemp(t)
	SetIntroSkipSec(40)
	SetOutroSkipSec(70)
	SetSkipCfg("s", "v", 20, 30)
	if SkipCfgCount() != 1 {
		t.Fatalf("应记录 1 部剧，got %d", SkipCfgCount())
	}
	// 两个都置 0：删记录、回落全局默认
	SetSkipCfg("s", "v", 0, 0)
	if SkipCfgCount() != 0 {
		t.Fatalf("全 0 时应删掉记录，got %d", SkipCfgCount())
	}
	cfg, own := FindSkipCfg("s", "v")
	if own || cfg.Intro != 40 || cfg.Outro != 70 {
		t.Fatalf("应回落到全局默认 40/70，got %+v own=%v", cfg, own)
	}
}

func TestSkipCfgEmptyKeyIgnored(t *testing.T) {
	initTemp(t)
	SetIntroSkipSec(10)
	// 任一维为空都不该写入，避免产生 "|" 这种脏 key
	SetSkipCfg("", "v", 5, 5)
	SetSkipCfg("s", "", 5, 5)
	SetSkipCfg("", "", 5, 5)
	if SkipCfgCount() != 0 {
		t.Fatalf("空 key 不应写入，got %d", SkipCfgCount())
	}
	cfg, own := FindSkipCfg("", "")
	if own || cfg.Intro != 10 {
		t.Fatalf("空 key 查询应回落到全局，got %+v own=%v", cfg, own)
	}
}

func TestSkipCfgPersisted(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "store.json")
	if err := Init(file); err != nil {
		t.Fatal(err)
	}
	SetSkipCfg("s", "v", 12, 34)
	// 重新 Init 模拟重启
	if err := Init(file); err != nil {
		t.Fatal(err)
	}
	cfg, own := FindSkipCfg("s", "v")
	if !own || cfg.Intro != 12 || cfg.Outro != 34 {
		t.Fatalf("重启后应仍在，got %+v own=%v", cfg, own)
	}
}

func TestMergeSync(t *testing.T) {
	initTemp(t)
	// 本地数据
	storeGroup := CreateFavGroup("本地组")
	ToggleFavorite(FavItem{SiteKey: "s1", VodID: "1", Name: "本地影片", GroupID: storeGroup.ID})
	UpdateHistoryPos(HistItem{SiteKey: "s1", VodID: "1", Name: "本地影片", EpIndex: 1, Pos: 1000, Dur: 2000, Time: 100})
	localGroupID := storeGroup.ID

	remote := SyncData{
		App: "yezhen", Version: 1,
		FavGroups: []FavGroup{
			{ID: "rg-new", Name: "远程组", Time: 10},
			{ID: "rg-same", Name: "本地组", Time: 20}, // 同名应映射到本地分组
		},
		Favorites: []FavItem{
			{SiteKey: "s2", VodID: "2", Name: "远程影片", GroupID: "rg-new"},
			{SiteKey: "s1", VodID: "1", Name: "本地影片", GroupID: "rg-same"},
		},
		History: []HistItem{
			{SiteKey: "s2", VodID: "2", Name: "远程影片", EpIndex: 3, Pos: 5000, Dur: 9000, Time: 200, WatchedEps: []int{1, 2, 3}},
			{SiteKey: "s1", VodID: "1", Name: "本地影片", EpIndex: 2, Pos: 6000, Dur: 9000, Time: 300, WatchedEps: []int{1, 2}},
			{SiteKey: "s3", VodID: "3", Name: "更旧影片", Time: 50},
		},
		WdHistory: []model.WdHistory{
			{SrcID: "wd", VodName: "网盘影片", EpIndex: 1, Pos: 100, Dur: 200, Time: 400},
		},
	}
	res := MergeSync(remote)
	if res.GroupsAdded != 1 || res.FavoritesAdded != 1 || res.HistoryAdded != 2 || res.WdAdded != 1 {
		t.Fatalf("合并计数不符: %+v", res)
	}
	// 同名分组映射成功后，已有收藏被补进本地组
	favs := Favorites()
	if !slices.ContainsFunc(favs, func(f FavItem) bool { return f.SiteKey == "s1" && f.VodID == "1" && f.GroupID == localGroupID }) {
		t.Fatalf("本地收藏未映射到本地分组: %+v", favs)
	}
	// 远程新收藏落到新分组
	var newGroupID string
	for _, g := range FavGroupList() {
		if g.Name == "远程组" {
			newGroupID = g.ID
		}
	}
	if !slices.ContainsFunc(favs, func(f FavItem) bool { return f.SiteKey == "s2" && f.VodID == "2" && f.GroupID == newGroupID }) {
		t.Fatalf("远程收藏未落到新分组: %+v", favs)
	}
	// 同一条历史取更新时间较新的，并保留已看集数并集
	h, ok := FindHistory("s1", "1")
	if !ok || h.Pos != 6000 || h.EpIndex != 2 {
		t.Fatalf("历史未按较新记录合并: %+v", h)
	}
	if !slices.Contains(h.WatchedEps, 1) || !slices.Contains(h.WatchedEps, 2) {
		t.Fatalf("已看集数并集丢失: %+v", h.WatchedEps)
	}
	if _, ok := FindHistory("s3", "3"); !ok {
		t.Fatal("新历史未合入")
	}
}

func TestSyncConfigDefaultsAndClamp(t *testing.T) {
	initTemp(t)
	c := GetSyncConfig()
	if c.Path != "/yezhen-sync.json" || c.IntervalMin != 15 {
		t.Fatalf("默认值不符: %+v", c)
	}
	SetSyncConfig(SyncConfig{SourceID: "s1", AutoUpload: true, MergeOnStart: true, IntervalMin: 0})
	c = GetSyncConfig()
	if c.Path != "/yezhen-sync.json" || c.IntervalMin != 15 || !c.AutoUpload || !c.MergeOnStart {
		t.Fatalf("保存后配置不符: %+v", c)
	}
	SetSyncConfig(SyncConfig{SourceID: "s1", Path: "/a.json", IntervalMin: 5000})
	if got := GetSyncConfig().IntervalMin; got != 1440 {
		t.Fatalf("间隔应上限 1440，实际 %d", got)
	}
}
