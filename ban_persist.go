package main

import (
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// banStateFile returns the on-disk location for the persisted ban store,
// derived from the plugin data dir. Empty when persistence is disabled or no dir.
func banStateFile(cfg pluginConfig) string {
	if !cfg.PersistState {
		return ""
	}
	dir := strings.TrimSpace(cfg.DataDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "bans.json")
}

// banStoreSaveFn is the disk write used by the persist worker / final flush.
// Tests may inject a failing implementation; production defaults to activeStore.Save.
var banStoreSaveFn = func(path string) error {
	return activeStore.Save(path)
}

// beforeBanPersistFinalFlush is optional (tests): runs after worker exit, before final Save.
var beforeBanPersistFinalFlush func()

// banPersistWorker coalesces ban-state Save calls from usage/dispose/restore.
// Usage callbacks only mark dirty; a single worker flushes and can stop/flush on shutdown.
type banPersistWorker struct {
	mu      sync.Mutex
	cond    *sync.Cond
	dirty   bool
	path    string
	stop    bool
	started bool
	wg      sync.WaitGroup
}

func newBanPersistWorker() *banPersistWorker {
	w := &banPersistWorker{}
	w.cond = sync.NewCond(&w.mu)
	return w
}

var globalBanPersist = newBanPersistWorker()

func startBanPersistWorker() {
	w := globalBanPersist
	w.mu.Lock()
	if w.started || w.stop {
		w.mu.Unlock()
		return
	}
	w.started = true
	w.wg.Add(1)
	w.mu.Unlock()
	go w.loop()
}

func stopBanPersistWorker() {
	w := globalBanPersist
	w.mu.Lock()
	if w.stop {
		started := w.started
		w.mu.Unlock()
		if started {
			w.wg.Wait()
		}
		if beforeBanPersistFinalFlush != nil {
			beforeBanPersistFinalFlush()
		}
		if err := flushBanPersistLocked(); err != nil {
			slog.Warn("usage-analytics: final ban persist after stop failed", "error", err)
		}
		return
	}
	w.stop = true
	w.cond.Broadcast()
	started := w.started
	w.mu.Unlock()
	if started {
		w.wg.Wait()
	}
	if beforeBanPersistFinalFlush != nil {
		beforeBanPersistFinalFlush()
	}
	if err := flushBanPersistLocked(); err != nil {
		slog.Warn("usage-analytics: final ban persist on stop failed", "error", err)
	}
	if globalBanPersist == w {
		globalBanPersist = newBanPersistWorker()
	}
}

func markBanStoreDirty() {
	cfg := loadedConfig()
	path := banStateFile(cfg)
	if path == "" {
		return
	}
	w := globalBanPersist
	w.mu.Lock()
	w.path = path
	w.dirty = true
	needStart := !w.started && !w.stop
	w.mu.Unlock()
	if needStart {
		startBanPersistWorker()
	}
	w.mu.Lock()
	w.cond.Signal()
	w.mu.Unlock()
}

func (w *banPersistWorker) loop() {
	defer w.wg.Done()
	backoff := 5 * time.Millisecond
	const maxBackoff = 200 * time.Millisecond
	for {
		w.mu.Lock()
		for !w.dirty && !w.stop {
			w.cond.Wait()
		}
		if w.stop {
			w.mu.Unlock()
			return
		}
		path := w.path
		w.dirty = false
		w.mu.Unlock()

		if path == "" {
			path = banStateFile(loadedConfig())
		}
		if path == "" {
			continue
		}
		if err := banStoreSaveFn(path); err != nil {
			slog.Warn("usage-analytics: failed to save ban state", "error", err)
			w.mu.Lock()
			w.dirty = true
			stop := w.stop
			w.mu.Unlock()
			if stop {
				return
			}
			time.Sleep(backoff)
			if backoff < maxBackoff {
				backoff *= 2
				if backoff > maxBackoff {
					backoff = maxBackoff
				}
			}
			continue
		}
		backoff = 5 * time.Millisecond
		time.Sleep(5 * time.Millisecond)
	}
}

func flushBanPersistLocked() error {
	path := banStateFile(loadedConfig())
	w := globalBanPersist
	w.mu.Lock()
	if w.path != "" {
		path = w.path
	}
	w.mu.Unlock()
	if path == "" {
		return nil
	}
	return banStoreSaveFn(path)
}

// flushBanPersistWorker forces a best-effort flush of the dirty flag for restore/shutdown.
func flushBanPersistWorker() error {
	if banStateFile(loadedConfig()) == "" {
		return nil
	}
	startBanPersistWorker()
	w := globalBanPersist
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		dirty := w.dirty
		stop := w.stop
		w.mu.Unlock()
		if stop {
			break
		}
		if !dirty {
			return flushBanPersistLocked()
		}
		w.mu.Lock()
		w.cond.Signal()
		w.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	return flushBanPersistLocked()
}
