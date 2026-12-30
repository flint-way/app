package server

// proactive 投递历史持久化：实现 core/proactive.Store 接口，
// 历史落盘到配置目录 proactive_deliveries.json。重启后门控的
// 24h 内容去重/DedupKey 去重/限频/最小间隔与重启前一致，
// 不再因内存历史丢失而重复投递同一晨报/任务完成通知。
// 文件格式为 snake_case DTO 数组，与 core 新版 proactive.FileStore
// 的 Delivery JSON 标签一致，core 升级后可直接替换实现。

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/flint-way/core/proactive"
)

// proactiveDeliveryDTO 是落盘格式（已发布 core 的 Delivery 无 JSON
// 标签，故本地 DTO 固定 snake_case 字段名）。
type proactiveDeliveryDTO struct {
	ID        string            `json:"id"`
	Title     string            `json:"title"`
	Body      string            `json:"body"`
	Source    string            `json:"source"`
	Kind      string            `json:"kind"`
	WakeupID  string            `json:"wakeup_id"`
	DedupKey  string            `json:"dedup_key,omitempty"`
	Hash      string            `json:"hash"`
	CreatedAt time.Time         `json:"created_at"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

func deliveryToDTO(d proactive.Delivery) proactiveDeliveryDTO {
	return proactiveDeliveryDTO{
		ID: d.ID, Title: d.Title, Body: d.Body, Source: d.Source,
		Kind: d.Kind, WakeupID: d.WakeupID, DedupKey: d.DedupKey,
		Hash: d.Hash, CreatedAt: d.CreatedAt, Metadata: d.Metadata,
	}
}

func dtoToDelivery(d proactiveDeliveryDTO) proactive.Delivery {
	return proactive.Delivery{
		ID: d.ID, Title: d.Title, Body: d.Body, Source: d.Source,
		Kind: d.Kind, WakeupID: d.WakeupID, DedupKey: d.DedupKey,
		Hash: d.Hash, CreatedAt: d.CreatedAt, Metadata: d.Metadata,
	}
}

const proactiveStoreMax = 1000

// proactiveFileStore 并发安全的投递历史文件存储（有界淘汰）。
type proactiveFileStore struct {
	mu    sync.RWMutex
	path  string
	max   int
	items []proactive.Delivery // 追加顺序（旧→新）
}

// proactiveStorePath 返回投递历史文件路径（与 settings.json 同目录）。
func (s *Server) proactiveStorePath() string {
	if s.proactiveStorePathOverride != "" {
		return s.proactiveStorePathOverride
	}
	return filepath.Join(filepath.Dir(s.resolveSettingsPath()), "proactive_deliveries.json")
}

// newProactiveFileStore 加载已有历史；文件损坏时告警并以空历史
// 继续（不阻断启动），但保留损坏文件不覆盖——下次 Append 前
// 先改名备份，避免去重历史被静默抹掉后重复投递无据可查。
func newProactiveFileStore(path string) *proactiveFileStore {
	st := &proactiveFileStore{path: path, max: proactiveStoreMax}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("proactive 投递历史读取失败，以空历史继续", "path", path, "err", err)
		}
		return st
	}
	if len(data) == 0 {
		return st
	}
	var dtos []proactiveDeliveryDTO
	if err := json.Unmarshal(data, &dtos); err != nil {
		slog.Error("proactive 投递历史损坏，已备份并以空历史继续（重启去重可能短暂失效）",
			"path", path, "err", err)
		_ = os.Rename(path, path+".corrupt")
		return st
	}
	for _, dto := range dtos {
		st.items = append(st.items, dtoToDelivery(dto))
	}
	st.trimLocked()
	return st
}

func (st *proactiveFileStore) trimLocked() {
	if st.max > 0 && len(st.items) > st.max {
		st.items = append([]proactive.Delivery(nil), st.items[len(st.items)-st.max:]...)
	}
}

// Append 实现 proactive.Store：追加并原子落盘，失败回滚内存。
func (st *proactiveFileStore) Append(_ context.Context, d proactive.Delivery) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	prev := st.items
	st.items = append(append([]proactive.Delivery(nil), st.items...), d.Clone())
	st.trimLocked()
	dtos := make([]proactiveDeliveryDTO, len(st.items))
	for i, d := range st.items {
		dtos[i] = deliveryToDTO(d)
	}
	data, err := json.Marshal(dtos)
	if err != nil {
		st.items = prev
		return err
	}
	dir := filepath.Dir(st.path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		st.items = prev
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		st.items = prev
		return err
	}
	if err := os.Rename(tmp, st.path); err != nil {
		_ = os.Remove(tmp)
		st.items = prev
		return err
	}
	return nil
}

// Recent 实现 proactive.Store，最新在前。
func (st *proactiveFileStore) Recent(_ context.Context, limit int) ([]proactive.Delivery, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	n := len(st.items)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]proactive.Delivery, 0, n)
	for i := len(st.items) - 1; i >= len(st.items)-n; i-- {
		out = append(out, st.items[i].Clone())
	}
	return out, nil
}
