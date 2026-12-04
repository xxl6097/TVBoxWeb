package api

// 播放历史/收藏的 WebDAV 自动同步。
//
// 两种自动行为：
//   - 服务启动后自动从云端合并一次（可配置重试）；
//   - 按间隔自动做「先合并云端，再上传合并结果」，避免多设备互相覆盖。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/xxl6097/TVBoxWeb/internal/model"
	"github.com/xxl6097/TVBoxWeb/internal/store"
	"github.com/xxl6097/TVBoxWeb/internal/webdav"
)

var syncOpMu sync.Mutex

func syncPayloadHash(d store.SyncData) string {
	d.ExportedAt = 0 // 导出时间每次不同，不能参与内容哈希
	b, _ := json.Marshal(d)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func readCloudSync(src model.WebdavSource, path string) (store.SyncData, bool, error) {
	target := webdav.SyncURL(src, path)
	raw, err := webdav.GetCtx(context.Background(), src, target)
	if err != nil {
		if errors.Is(err, webdav.ErrSyncNotFound) {
			return store.SyncData{}, false, nil
		}
		return store.SyncData{}, false, err
	}
	var data store.SyncData
	if err := json.Unmarshal(raw, &data); err != nil {
		return store.SyncData{}, false, fmt.Errorf("同步文件不是合法 JSON：%v", err)
	}
	if data.App != "" && data.App != "yezhen" {
		return store.SyncData{}, false, fmt.Errorf("同步文件格式不正确：不是夜帧影视的同步数据")
	}
	return data, true, nil
}

func uploadCloudSync(src model.WebdavSource, path string) (store.SyncData, string, error) {
	data := store.SyncSnapshot()
	hash := syncPayloadHash(data)
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return data, "", fmt.Errorf("生成同步文件失败：%v", err)
	}
	target := webdav.SyncURL(src, path)
	if err := webdav.PutCtx(context.Background(), src, target, b); err != nil {
		return data, "", err
	}
	return data, hash, nil
}

func mergeCloudSync(src model.WebdavSource, path string) (store.SyncMergeResult, bool, error) {
	data, exists, err := readCloudSync(src, path)
	if err != nil || !exists {
		return store.SyncMergeResult{}, exists, err
	}
	return store.MergeSync(data), true, nil
}

// StartSyncWorker 启动后台同步协程；stop 关闭后退出。
func StartSyncWorker(stop <-chan struct{}, logger *log.Logger) {
	if logger == nil {
		logger = log.Default()
	}
	go func() {
		// 等服务起来、可信域名刷新完成后再开始
		select {
		case <-time.After(5 * time.Second):
		case <-stop:
			return
		}
		startupPending := true
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			cfg := store.GetSyncConfig()
			if cfg.SourceID != "" {
				src, ok := findWebdavSource(cfg.SourceID)
				if !ok {
					store.SetSyncState(cfg.LastUpload, cfg.LastMerge, cfg.LastHash, "同步网盘不存在，请重新选择")
				} else {
					if startupPending {
						if !cfg.MergeOnStart {
							startupPending = false
						} else if _, exists, err := mergeCloudSync(src, cfg.Path); err != nil {
							store.SetSyncState(cfg.LastUpload, cfg.LastMerge, cfg.LastHash, "启动合并失败："+err.Error())
							logger.Printf("[sync] 启动合并失败: %v", err)
						} else {
							startupPending = false
							newHash := cfg.LastHash
							if exists {
								// 合并可能改变本地数据；清掉哈希，下一轮自动上传会补传
								newHash = ""
							}
							store.SetSyncState(cfg.LastUpload, time.Now().UnixMilli(), newHash, "")
						}
					}
					if cfg.AutoUpload && !startupPending {
						interval := time.Duration(cfg.IntervalMin) * time.Minute
						due := cfg.LastUpload == 0 || time.Since(time.UnixMilli(cfg.LastUpload)) >= interval
						if due {
							if err := autoSyncOnce(src, cfg); err != nil {
								logger.Printf("[sync] 自动同步失败: %v", err)
							}
						}
					}
				}
			}
			select {
			case <-tick.C:
			case <-stop:
				return
			}
		}
	}()
}

// autoSyncOnce 先并云端，再把合并后的本地数据传回去（内容没变则跳过上传）。
func autoSyncOnce(src model.WebdavSource, cfg store.SyncConfig) error {
	syncOpMu.Lock()
	defer syncOpMu.Unlock()

	// 先读云端；读不到就报错，不要拿本地数据盲目覆盖云端
	data, exists, err := readCloudSync(src, cfg.Path)
	if err != nil {
		store.SetSyncState(cfg.LastUpload, cfg.LastMerge, cfg.LastHash, err.Error())
		return err
	}
	if exists {
		store.MergeSync(data)
		cfg.LastMerge = time.Now().UnixMilli()
	}

	snapshot := store.SyncSnapshot()
	hash := syncPayloadHash(snapshot)
	if hash == cfg.LastHash && exists {
		store.SetSyncState(cfg.LastUpload, cfg.LastMerge, cfg.LastHash, "")
		return nil
	}
	b, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	target := webdav.SyncURL(src, cfg.Path)
	if err := webdav.PutCtx(context.Background(), src, target, b); err != nil {
		store.SetSyncState(cfg.LastUpload, cfg.LastMerge, cfg.LastHash, err.Error())
		return err
	}
	store.SetSyncState(time.Now().UnixMilli(), cfg.LastMerge, hash, "")
	return nil
}
