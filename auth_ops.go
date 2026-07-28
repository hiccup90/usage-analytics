package main

import (
	"strings"
	"sync"
)

// 对每个 authID 串行化“网络变更 + 本地 ban 提交”路径，防止 disable/restore/unban
// 竞争导致 CPA 与本地 ban 池状态发散。移植自 grok-inspection 的 auth_ops.go。
//
// 与 grok-inspection 的差异：这里用引用计数回收锁条目。usage-analytics 的
// authID 来自 usage.handle 的真实凭证流，长期运行会出现大量一次性 authID；
// 若只往 map 里塞而不回收，锁表会随凭证轮换缓慢无界增长。
type authOpLock struct {
	mu   sync.Mutex
	refs int
}

var (
	authOpMu    sync.Mutex
	authOpLocks = map[string]*authOpLock{}
)

func withAuthOp(authID string, fn func() error) error {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		return fn()
	}
	lock := acquireAuthOpLock(authID)
	lock.mu.Lock()
	defer func() {
		lock.mu.Unlock()
		releaseAuthOpLock(authID)
	}()
	return fn()
}

func acquireAuthOpLock(authID string) *authOpLock {
	authOpMu.Lock()
	defer authOpMu.Unlock()
	lock := authOpLocks[authID]
	if lock == nil {
		lock = &authOpLock{}
		authOpLocks[authID] = lock
	}
	lock.refs++
	return lock
}

// releaseAuthOpLock drops the entry once no goroutine holds or waits on it, so
// the lock table stays proportional to in-flight operations, not to the total
// number of auth IDs ever seen.
func releaseAuthOpLock(authID string) {
	authOpMu.Lock()
	defer authOpMu.Unlock()
	lock := authOpLocks[authID]
	if lock == nil {
		return
	}
	lock.refs--
	if lock.refs <= 0 {
		delete(authOpLocks, authID)
	}
}

func authOpLockCount() int {
	authOpMu.Lock()
	defer authOpMu.Unlock()
	return len(authOpLocks)
}
