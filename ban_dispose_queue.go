package main

import (
	"log/slog"
	"strings"
	"sync"
)

// banDisposeQueue 是有界的后台队列，承接 usage.handle 命中后需要执行的 CPA
// disable PATCH。移植自 grok-inspection 的 ban_dispose_queue.go。
//
// 语义：
//   - 容量只统计排队中的工作（pending / order 长度）；已被 worker 取走的在途工作
//     不占用槽位。
//   - 排队期间按 authID 去重：二次入队只更新 revision。
//   - 队列满时 enqueue 返回 false 且不阻塞；调用方保留本地 ban 为未同步，交由恢复
//     循环/重试补齐。
//   - 关闭时丢弃排队工作（本地 ban 保持未同步），只等待在途 apply 完成。
//
// CPA Usage Manager 是单线程的；usage.handle 绝不能阻塞在 Management PATCH 或慢磁盘 IO 上。
const banDisposeQueueCapacity = 256

type banDisposeQueue struct {
	mu       sync.Mutex
	cond     *sync.Cond
	pending  map[string]uint64
	order    []string
	capacity int
	queued   int
	workers  int
	stopping bool
	started  bool
	wg       sync.WaitGroup
	inFlight int
}

var globalBanDispose = newBanDisposeQueue(banDisposeQueueCapacity, 2)

func newBanDisposeQueue(capacity, workers int) *banDisposeQueue {
	if capacity <= 0 {
		capacity = banDisposeQueueCapacity
	}
	if workers <= 0 {
		workers = 1
	}
	q := &banDisposeQueue{
		pending:  make(map[string]uint64),
		order:    make([]string, 0, capacity),
		capacity: capacity,
		workers:  workers,
	}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func startBanDisposeWorkers() {
	globalBanDispose.startWorkers()
}

func (q *banDisposeQueue) startWorkers() {
	q.mu.Lock()
	if q.stopping || q.started {
		q.mu.Unlock()
		return
	}
	q.started = true
	n := q.workers
	for i := 0; i < n; i++ {
		q.wg.Add(1)
		go q.worker()
	}
	q.mu.Unlock()
}

// stopBanDisposeWorkers 丢弃排队工作（本地 ban 保持未同步），只等待在途 apply，
// 然后持久化 ban 状态，供重载后恢复/重试。
func stopBanDisposeWorkers() {
	q := globalBanDispose
	q.mu.Lock()
	if q.stopping {
		started := q.started
		q.mu.Unlock()
		if started {
			q.wg.Wait()
		}
		return
	}
	q.stopping = true
	q.pending = make(map[string]uint64)
	q.order = q.order[:0]
	q.queued = 0
	started := q.started
	q.cond.Broadcast()
	q.mu.Unlock()
	if started {
		q.wg.Wait()
	}
	if globalBanDispose == q {
		globalBanDispose = newBanDisposeQueue(banDisposeQueueCapacity, q.workers)
	}
	if err := saveActiveStoreErr(); err != nil {
		slog.Warn("usage-analytics: failed to persist ban state on dispose shutdown", "error", err)
	}
}

func (q *banDisposeQueue) worker() {
	defer q.wg.Done()
	for {
		q.mu.Lock()
		for !q.stopping && len(q.order) == 0 {
			q.cond.Wait()
		}
		if len(q.order) == 0 {
			q.mu.Unlock()
			return
		}
		authID := strings.TrimSpace(q.order[0])
		q.order = q.order[1:]
		rev, exists := q.pending[authID]
		if exists {
			delete(q.pending, authID)
		}
		q.queued = len(q.order)
		q.inFlight++
		q.mu.Unlock()

		if exists && authID != "" {
			applyBanDispose(authID, rev)
		}

		q.mu.Lock()
		q.inFlight--
		if q.stopping && len(q.order) == 0 {
			q.cond.Broadcast()
		}
		q.mu.Unlock()
	}
}

func enqueueBanDispose(authID string, revision uint64) bool {
	q := globalBanDispose
	q.mu.Lock()
	stopping := q.stopping
	q.mu.Unlock()
	if stopping {
		return false
	}
	startBanDisposeWorkers()
	return q.enqueue(authID, revision)
}

// enqueue 是容量/去重核心。容量只统计排队（len(order)），不含在途工作。
func (q *banDisposeQueue) enqueue(authID string, revision uint64) bool {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopping {
		return false
	}
	if _, exists := q.pending[authID]; exists {
		if revision > q.pending[authID] {
			q.pending[authID] = revision
		}
		return true
	}
	if q.queued >= q.capacity {
		return false
	}
	q.pending[authID] = revision
	q.order = append(q.order, authID)
	q.queued = len(q.order)
	q.cond.Signal()
	return true
}

func applyBanDispose(authID string, expectedRev uint64) {
	_ = applyBanDisposeWithStore(activeStore, authID, expectedRev)
}

func applyBanDisposeWithStore(store *banStore, authID string, expectedRev uint64) error {
	authID = strings.TrimSpace(authID)
	if authID == "" || store == nil {
		return nil
	}
	return withAuthOp(authID, func() error {
		entry, ok := store.Get(authID)
		if !ok {
			return nil
		}
		if expectedRev != 0 && entry.Revision != expectedRev && entry.CpaSynced {
			return nil
		}
		errDisable := disableAuthInCPA(authID)
		current, still := store.Get(authID)
		if !still {
			return errDisable
		}
		if expectedRev != 0 && current.Revision != expectedRev && current.CpaSynced {
			return errDisable
		}
		if errDisable != nil {
			store.UpdateCpaSyncState(authID, false, sanitizeCPASyncError(errDisable))
			slog.Warn("usage-analytics: background disable failed", "auth_id", authID, "error", sanitizeCPASyncError(errDisable))
		} else if expectedRev == 0 || current.Revision == expectedRev || !current.CpaSynced {
			store.UpdateCpaSyncState(authID, true, "")
		}
		markBanStoreDirty()
		return errDisable
	})
}

func sanitizeCPASyncError(err error) string {
	if err == nil {
		return ""
	}
	msg := sanitizeInline(err.Error())
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.ReplaceAll(msg, "\r", " ")
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	return msg
}
