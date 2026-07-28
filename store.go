package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type analyticsStore struct {
	mu       sync.RWMutex
	cfg      pluginConfig
	salt     []byte
	queue    chan usageEvent
	stop     chan struct{}
	done     chan struct{}
	events   []usageEvent
	recent   []usageEvent
	accepted atomic.Uint64
	dropped  atomic.Uint64
	lastErr  atomic.Value
}

var storeMu sync.Mutex
var activeAnalyticsStore *analyticsStore

func startAnalyticsStore(cfg pluginConfig) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	if activeAnalyticsStore != nil {
		return activeAnalyticsStore.reconfigure(cfg)
	}
	st, err := newAnalyticsStore(cfg)
	if err != nil {
		return err
	}
	activeAnalyticsStore = st
	return nil
}

func reconfigureAnalyticsStore(cfg pluginConfig) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	if activeAnalyticsStore == nil {
		st, err := newAnalyticsStore(cfg)
		if err != nil {
			return err
		}
		activeAnalyticsStore = st
		return nil
	}
	return activeAnalyticsStore.reconfigure(cfg)
}

func shutdownAnalyticsStore() {
	storeMu.Lock()
	st := activeAnalyticsStore
	activeAnalyticsStore = nil
	storeMu.Unlock()
	if st != nil {
		st.shutdown()
		resetFilteredEventsCache()
	}
}

func ensureAnalyticsStore() (*analyticsStore, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	if activeAnalyticsStore != nil {
		return activeAnalyticsStore, nil
	}
	cfg := loadedConfig()
	st, err := newAnalyticsStore(cfg)
	if err != nil {
		return nil, err
	}
	activeAnalyticsStore = st
	return st, nil
}

func currentAnalyticsSalt() []byte {
	storeMu.Lock()
	st := activeAnalyticsStore
	storeMu.Unlock()
	if st == nil {
		return nil
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	return append([]byte(nil), st.salt...)
}

func newAnalyticsStore(cfg pluginConfig) (*analyticsStore, error) {
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = defaultPluginConfig().QueueSize
	}
	salt, err := loadOrCreateSalt(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	st := &analyticsStore{
		cfg:    cfg,
		salt:   salt,
		queue:  make(chan usageEvent, cfg.QueueSize),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
		events: make([]usageEvent, 0, 1024),
		recent: make([]usageEvent, 0, cfg.RecentLimit),
	}
	if err := st.loadFromDisk(); err != nil {
		st.setLastError(err)
	}
	// The filtered-events cache is process-global and keyed by filter only, so a
	// store swap (data_dir change, re-register) must invalidate it.
	resetFilteredEventsCache()
	go st.writer()
	return st, nil
}

func (s *analyticsStore) reconfigure(cfg pluginConfig) error {
	s.mu.Lock()
	oldDir := s.cfg.DataDir
	s.cfg = cfg
	s.mu.Unlock()
	if filepath.Clean(oldDir) != filepath.Clean(cfg.DataDir) {
		s.shutdown()
		st, err := newAnalyticsStore(cfg)
		if err != nil {
			return err
		}
		activeAnalyticsStore = st
		return nil
	}
	s.trimRetention(time.Now())
	return nil
}

func (s *analyticsStore) shutdown() {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	<-s.done
}

func (s *analyticsStore) enqueue(ev usageEvent) bool {
	select {
	case s.queue <- ev:
		s.accepted.Add(1)
		return true
	default:
		s.dropped.Add(1)
		return false
	}
}

func (s *analyticsStore) queueDepth() int    { return len(s.queue) }
func (s *analyticsStore) queueCapacity() int { return cap(s.queue) }

func (s *analyticsStore) writer() {
	defer close(s.done)
	interval := time.Duration(s.cfg.FlushIntervalMS) * time.Millisecond
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	batch := make([]usageEvent, 0, 128)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := s.appendBatch(batch); err != nil {
			s.setLastError(err)
			slog.Warn("usage-analytics: write usage batch failed", "error", err)
		} else {
			s.addEvents(batch)
		}
		batch = batch[:0]
	}
	for {
		select {
		case ev := <-s.queue:
			batch = append(batch, ev)
			if len(batch) >= 100 {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-s.stop:
			for {
				select {
				case ev := <-s.queue:
					batch = append(batch, ev)
				default:
					flush()
					return
				}
			}
		}
	}
}

func (s *analyticsStore) appendBatch(batch []usageEvent) error {
	byDate := map[string][]usageEvent{}
	for _, ev := range batch {
		day := ev.RequestedAt.UTC().Format("2006-01-02")
		byDate[day] = append(byDate[day], ev)
	}
	for day, events := range byDate {
		path := filepath.Join(s.cfg.DataDir, "events", day+".jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		w := bufio.NewWriter(f)
		for _, ev := range events {
			raw, err := json.Marshal(ev)
			if err != nil {
				_ = f.Close()
				return err
			}
			if _, err := w.Write(append(raw, '\n')); err != nil {
				_ = f.Close()
				return err
			}
		}
		if err := w.Flush(); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	s.cleanupRetentionFiles(time.Now())
	return nil
}

func (s *analyticsStore) addEvents(events []usageEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, events...)
	s.recent = append(s.recent, events...)
	limit := s.cfg.RecentLimit
	if limit <= 0 {
		limit = 1000
	}
	if len(s.recent) > limit {
		s.recent = append([]usageEvent(nil), s.recent[len(s.recent)-limit:]...)
	}
	s.trimRetentionLocked(time.Now())
	bumpAnalyticsDataGen()
}

func (s *analyticsStore) loadFromDisk() error {
	eventsDir := filepath.Join(s.cfg.DataDir, "events")
	entries, err := os.ReadDir(eventsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	cutoff := time.Now().Add(-retentionDuration(s.cfg))
	var files []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jsonl") {
			continue
		}
		day := strings.TrimSuffix(ent.Name(), ".jsonl")
		if t, err := time.Parse("2006-01-02", day); err == nil && t.Add(24*time.Hour).Before(cutoff) {
			continue
		}
		files = append(files, filepath.Join(eventsDir, ent.Name()))
	}
	sort.Strings(files)
	var loaded []usageEvent
	for _, path := range files {
		fileEvents, err := readEventsFile(path)
		if err != nil {
			return err
		}
		loaded = append(loaded, fileEvents...)
	}
	s.mu.Lock()
	s.events = loaded
	s.recent = append([]usageEvent(nil), loaded...)
	if len(s.recent) > s.cfg.RecentLimit {
		s.recent = s.recent[len(s.recent)-s.cfg.RecentLimit:]
	}
	s.trimRetentionLocked(time.Now())
	s.mu.Unlock()
	bumpAnalyticsDataGen()
	return nil
}

func readEventsFile(path string) ([]usageEvent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []usageEvent
	scanner := bufio.NewScanner(f)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev usageEvent
		if err := json.Unmarshal([]byte(line), &ev); err == nil && !ev.RequestedAt.IsZero() {
			out = append(out, ev)
		}
	}
	return out, scanner.Err()
}

func (s *analyticsStore) trimRetention(now time.Time) {
	s.mu.Lock()
	s.trimRetentionLocked(now)
	s.mu.Unlock()
	bumpAnalyticsDataGen()
}

func (s *analyticsStore) trimRetentionLocked(now time.Time) {
	cutoff := now.Add(-retentionDuration(s.cfg))
	keep := s.events[:0]
	for _, ev := range s.events {
		if ev.RequestedAt.After(cutoff) || ev.RequestedAt.Equal(cutoff) {
			keep = append(keep, ev)
		}
	}
	s.events = keep
}

func (s *analyticsStore) cleanupRetentionFiles(now time.Time) {
	eventsDir := filepath.Join(s.cfg.DataDir, "events")
	entries, err := os.ReadDir(eventsDir)
	if err != nil {
		return
	}
	cutoff := now.Add(-retentionDuration(s.cfg))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jsonl") {
			continue
		}
		day := strings.TrimSuffix(ent.Name(), ".jsonl")
		t, err := time.Parse("2006-01-02", day)
		if err != nil {
			continue
		}
		if t.Add(24 * time.Hour).Before(cutoff) {
			_ = os.Remove(filepath.Join(eventsDir, ent.Name()))
		}
	}
}

func (s *analyticsStore) snapshotEvents() []usageEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]usageEvent, len(s.events))
	copy(out, s.events)
	return out
}

// filterEvents filters in place under the read lock so a dashboard fan-out does
// not copy the full retention window once per endpoint. The result is a fresh
// slice; callers must treat it as read-only because it is shared via the
// aggregate cache.
func (s *analyticsStore) filterEvents(f queryFilter) []usageEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return filterEvents(s.events, f)
}

func (s *analyticsStore) snapshotRecent() []usageEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]usageEvent, len(s.recent))
	copy(out, s.recent)
	return out
}

func (s *analyticsStore) setLastError(err error) {
	if err != nil {
		s.lastErr.Store(err.Error())
	}
}

func (s *analyticsStore) lastError() string {
	if v, ok := s.lastErr.Load().(string); ok {
		return v
	}
	return ""
}

func (s *analyticsStore) status() map[string]any {
	cfg := loadedConfig()
	return map[string]any{
		"ok":                     true,
		"plugin":                 pluginName,
		"version":                pluginVersion,
		"data_dir":               cfg.DataDir,
		"retention_days":         cfg.RetentionDays,
		"accepted_usage_records": s.accepted.Load(),
		"dropped_usage_records":  s.dropped.Load(),
		"queue_depth":            s.queueDepth(),
		"queue_capacity":         s.queueCapacity(),
		"events_loaded":          len(s.snapshotEvents()),
		"last_writer_error":      s.lastError(),
		"cost_estimate": map[string]any{
			"available": false,
			"note":      "Cost estimation is not configured in v0.1.0.",
		},
	}
}

func storeStatus() map[string]any {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("init store: %v", err)}
	}
	return st.status()
}
