package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// banStore 是自动禁用记录的内存权威副本，落盘只是快照。移植自
// grok-inspection 的 banStore：并发安全、带 CAS revision、串行化 Save。
type banStore struct {
	mu   sync.RWMutex
	bans map[string]banEntry
	rev  uint64 // 单调递增 revision，用于 CAS 删除与并发恢复

	// 串行化 Save，保证并发的 usage/restore/unban 不会用旧快照覆盖新快照。
	saveMu      sync.Mutex
	saveCond    *sync.Cond
	savePending []banEntry
	savePath    string
	saveGen     uint64
	saveWritten uint64
	saveWriting bool
}

func newBanStore() *banStore {
	s := &banStore{bans: make(map[string]banEntry)}
	s.saveCond = sync.NewCond(&s.saveMu)
	return s
}

func (s *banStore) Set(entry banEntry) {
	if entry.AuthID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.bans[entry.AuthID]; ok {
		// 永久禁用不能被后续的 429 短窗口覆盖；同一凭证的 quota 事件则使用最新
		// 的恢复时间，避免早期兜底窗口（例如 24 小时）遮住后续准确的响应头。
		if existing.ResetSource == resetSourceManual && entry.ResetSource != resetSourceManual {
			entry.ResetAt = existing.ResetAt
			entry.ResetSource = existing.ResetSource
			entry.Category = existing.Category
			entry.StatusCode = existing.StatusCode
		} else if existing.Category != banCategoryQuota || entry.Category != banCategoryQuota {
			if existing.ResetAt.After(entry.ResetAt) {
				entry.ResetAt = existing.ResetAt
				entry.ResetSource = existing.ResetSource
				entry.Category = existing.Category
				entry.StatusCode = existing.StatusCode
			}
		}
	}
	s.rev++
	entry.Revision = s.rev
	s.bans[entry.AuthID] = entry
}

func (s *banStore) Get(authID string) (banEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.bans[authID]
	return entry, ok
}

func (s *banStore) Delete(authID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.bans[authID]; !ok {
		return false
	}
	delete(s.bans, authID)
	return true
}

// DeleteIf 只在存储的 revision 仍等于 expected 时删除，避免误删并发写入的新 ban。
func (s *banStore) DeleteIf(authID string, revision uint64) bool {
	deleted, _, _ := s.DeleteIfOrCurrent(authID, revision)
	return deleted
}

// DeleteIfOrCurrent 在 store.mu 下原子地删除 revision 匹配的条目。若存在并发写入
// 的新条目（revision 不匹配），返回该活动条目，调用方可据此重新 disable CPA。
//
//	deleted=true                 -> 已删除；present=false
//	deleted=false, present=false -> 无此条目（已消失）
//	deleted=false, present=true  -> 条目仍在；current 是活动条目
func (s *banStore) DeleteIfOrCurrent(authID string, expected uint64) (deleted bool, current banEntry, present bool) {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		return false, banEntry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.bans[authID]
	if !ok {
		return false, banEntry{}, false
	}
	if entry.Revision == expected {
		delete(s.bans, authID)
		return true, banEntry{}, false
	}
	return false, entry, true
}

// UnsyncedCPA 返回尚未成功同步到 CPA 的 ban（后台需重试 disable）。
func (s *banStore) UnsyncedCPA() []banEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]banEntry, 0)
	for _, entry := range s.bans {
		if !entry.CpaSynced {
			out = append(out, entry)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].BannedAt.Before(out[j].BannedAt)
	})
	return out
}

// UpdateCpaSyncState 设置同步标志与可选的最近错误（成功时清空）。
func (s *banStore) UpdateCpaSyncState(authID string, synced bool, syncErr string) {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.bans[authID]
	if !ok {
		return
	}
	entry.CpaSynced = synced
	if synced {
		entry.CpaSyncError = ""
	} else if strings.TrimSpace(syncErr) != "" {
		entry.CpaSyncError = strings.TrimSpace(syncErr)
	}
	s.bans[authID] = entry
}

func (s *banStore) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bans = make(map[string]banEntry)
}

// Expired 返回 reset_at 已到期的 authID（含永久 ban；调用方自行按 reset_source 过滤）。
func (s *banStore) Expired(now time.Time) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	expired := make([]string, 0)
	for authID, entry := range s.bans {
		if !entry.ResetAt.After(now) {
			expired = append(expired, authID)
		}
	}
	return expired
}

func (s *banStore) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.bans)
}

// All 返回所有 ban 条目（含到期待恢复的条目），按 reset_at 升序。
func (s *banStore) All() []banEntry {
	return s.snapshotEntries()
}

func (s *banStore) snapshotEntries() []banEntry {
	s.mu.RLock()
	out := make([]banEntry, 0, len(s.bans))
	for _, entry := range s.bans {
		out = append(out, entry)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].ResetAt.Before(out[j].ResetAt)
	})
	return out
}

// Save 写入 ban 状态。并发 Save 被串行化，只保证最新快照落盘；阻塞直到本次或
// 更新的写入完成。快照在 saveMu 下获取，避免把更大的 gen 关联到更旧的快照。
func (s *banStore) Save(path string) error {
	if path == "" {
		return nil
	}

	s.saveMu.Lock()
	entries := s.snapshotEntries()
	s.saveGen++
	myGen := s.saveGen
	s.savePending = entries
	s.savePath = path

	for s.saveWritten < myGen {
		if s.saveWriting {
			s.saveCond.Wait()
			continue
		}
		s.saveWriting = true
		var writeErr error
		for s.savePending != nil {
			current := append([]banEntry(nil), s.savePending...)
			writeGen := s.saveGen
			writePath := s.savePath
			s.savePending = nil
			s.saveMu.Unlock()

			writeErr = writeBanEntries(writePath, current)

			s.saveMu.Lock()
			if writeErr != nil {
				if s.savePending == nil {
					s.savePending = current
					s.savePath = writePath
				}
				break
			}
			s.saveWritten = writeGen
		}
		s.saveWriting = false
		s.saveCond.Broadcast()
		if writeErr != nil && s.saveWritten < myGen {
			s.saveMu.Unlock()
			return writeErr
		}
	}
	s.saveMu.Unlock()
	return nil
}

func writeBanEntries(path string, entries []banEntry) error {
	if entries == nil {
		entries = []banEntry{}
	}
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".usage-analytics-bans-*.tmp")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(raw); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, path)
}

func (s *banStore) Load(path string) error {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	// 先解码到临时结构：JSON 损坏时绝不清空内存中的活动 ban。
	var encoded []struct {
		AuthID       string    `json:"auth_id"`
		Provider     string    `json:"provider"`
		Category     string    `json:"category"`
		StatusCode   int       `json:"status_code"`
		ErrorCode    string    `json:"error_code"`
		BannedAt     time.Time `json:"banned_at"`
		ResetAt      time.Time `json:"reset_at"`
		ResetSource  string    `json:"reset_source"`
		TraceID      string    `json:"trace_id"`
		CpaSynced    *bool     `json:"cpa_synced"`
		Revision     uint64    `json:"revision"`
		CpaSyncError string    `json:"cpa_sync_error"`
	}
	if err := json.Unmarshal(raw, &encoded); err != nil {
		return err
	}
	next := make(map[string]banEntry, len(encoded))
	var maxRev uint64
	for _, item := range encoded {
		if item.AuthID == "" {
			continue
		}
		entry := banEntry{
			AuthID:       item.AuthID,
			Provider:     item.Provider,
			Category:     item.Category,
			StatusCode:   item.StatusCode,
			ErrorCode:    item.ErrorCode,
			BannedAt:     item.BannedAt,
			ResetAt:      item.ResetAt,
			ResetSource:  item.ResetSource,
			TraceID:      item.TraceID,
			CpaSynced:    true, // 旧文件默认视为已同步
			Revision:     item.Revision,
			CpaSyncError: item.CpaSyncError,
		}
		if item.CpaSynced != nil {
			entry.CpaSynced = *item.CpaSynced
		}
		if entry.Revision > maxRev {
			maxRev = entry.Revision
		}
		next[entry.AuthID] = entry
	}
	s.mu.Lock()
	s.bans = next
	if maxRev == 0 {
		var rev uint64
		for id, entry := range s.bans {
			rev++
			entry.Revision = rev
			s.bans[id] = entry
		}
		s.rev = rev
	} else {
		s.rev = maxRev
	}
	s.mu.Unlock()
	return nil
}
