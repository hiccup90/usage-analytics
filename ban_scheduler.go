package main

import (
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"usage-analytics/cpasdk/pluginapi"
)

var (
	activeStore = newBanStore()

	restoreOnce   sync.Once
	restoreStopMu sync.Mutex
	restoreStop   chan struct{}
	restoreDone   chan struct{}
	// restoreInterval controls background cooldown recovery. Overridable in tests.
	restoreInterval = 30 * time.Second
)

// maybeAutoban is the non-blocking auto-disable entry called from usage.handle.
// It detects a bannable failure, records a local ban, and enqueues a bounded
// background CPA PATCH. It must return quickly: no inline CPA call / disk write.
func maybeAutoban(record pluginapi.UsageRecord, cfg pluginConfig, now time.Time) {
	if !cfg.AutobanEnabled {
		return
	}
	entry, ok := detectBan(record, cfg, now)
	if !ok {
		return
	}
	if existing, exists := activeStore.Get(entry.AuthID); exists && existing.CpaSynced && existing.ResetAt.After(now) && !entry.ResetAt.After(existing.ResetAt) {
		return
	}
	// Keep local ban first so restore/UI exclude the account even if CPA PATCH fails.
	entry.CpaSynced = false
	entry.CpaSyncError = ""
	activeStore.Set(entry)
	entry, _ = activeStore.Get(entry.AuthID)
	slog.Info("usage-analytics: autoban match",
		"provider", entry.Provider,
		"auth_id", entry.AuthID,
		"category", entry.Category,
		"status_code", entry.StatusCode,
		"error_code", entry.ErrorCode,
		"reset_source", entry.ResetSource,
		"reset_at", entry.ResetAt.Format(time.RFC3339),
	)
	// Bounded background queue; on full, leave unsynced for restore/retry.
	if !enqueueBanDispose(entry.AuthID, entry.Revision) {
		slog.Warn("usage-analytics: ban dispose queue full; left unsynced",
			"auth_id", entry.AuthID,
		)
		activeStore.UpdateCpaSyncState(entry.AuthID, false, "dispose queue full")
	}
	// Coalesced dirty persist: never spawn unbounded Save goroutines from usage path.
	markBanStoreDirty()
}

// restoreExpiredBans re-enables timed (quota/429) bans whose reset_at has passed.
// Manual bans (reset_source=manual_unban: 401/402/403) are never auto-restored.
// Failed enables keep the ban entry so the next tick can retry.
// Missing auth files are dropped so pending_restore cannot get stuck forever.
func restoreExpiredBans(store *banStore, now time.Time) (restored, failed int) {
	dirty := false
	// Retry CPA disable for still-active bans that only exist locally.
	// Skip expired entries so the enable path can restore them without a disable race.
	for _, entry := range store.UnsyncedCPA() {
		if !entry.ResetAt.After(now) {
			continue
		}
		expectedRev := entry.Revision
		var errDisable error
		_ = withAuthOp(entry.AuthID, func() error {
			errDisable = disableAuthInCPA(entry.AuthID)
			return nil
		})
		if errDisable != nil {
			// Auth already gone from CPA: drop local ban (incl. manual 401/402/403) so we
			// do not retry forever. Other errors keep the entry for the next tick.
			if isAuthFileNotFoundError(errDisable) {
				if store.DeleteIf(entry.AuthID, expectedRev) {
					dirty = true
					slog.Info("usage-analytics: dropped ban for missing auth during disable retry",
						"auth_id", entry.AuthID,
						"category", entry.Category,
					)
				}
				continue
			}
			slog.Warn("usage-analytics: retry disable auth in CPA failed", "auth_id", entry.AuthID, "error", errDisable)
			store.UpdateCpaSyncState(entry.AuthID, false, sanitizeCPASyncError(errDisable))
			dirty = true
			continue
		}
		store.UpdateCpaSyncState(entry.AuthID, true, "")
		dirty = true
	}

	for _, authID := range store.Expired(now) {
		entry, ok := store.Get(authID)
		if !ok {
			continue
		}
		// Permanent / manual bans: leave until operator unbans.
		if entry.ResetSource == resetSourceManual {
			continue
		}
		expectedRev := entry.Revision
		var enabled bool
		var errEnable error
		var keptNewer bool
		_ = withAuthOp(authID, func() error {
			enabled, errEnable = enableAuthInCPAAllowMissing(authID, "")
			if errEnable != nil {
				return errEnable
			}
			// Atomic delete-or-observe after enable: if a newer ban landed during
			// the enable call, DeleteIfOrCurrent returns it and we re-disable.
			deleted, current, present := store.DeleteIfOrCurrent(authID, expectedRev)
			if deleted {
				restored++
				if enabled {
					slog.Info("usage-analytics: re-enabled expired ban",
						"auth_id", authID,
						"category", entry.Category,
						"reset_source", entry.ResetSource,
					)
				} else {
					slog.Info("usage-analytics: dropped ban for missing auth",
						"auth_id", authID,
						"category", entry.Category,
					)
				}
				return nil
			}
			if !present {
				return nil
			}
			_ = current
			keptNewer = true
			if errDisable := disableAuthInCPA(authID); errDisable != nil {
				store.UpdateCpaSyncState(authID, false, sanitizeCPASyncError(errDisable))
				slog.Warn("usage-analytics: re-disable after concurrent ban failed", "auth_id", authID, "error", errDisable)
			} else {
				store.UpdateCpaSyncState(authID, true, "")
			}
			dirty = true
			return nil
		})
		if errEnable != nil {
			failed++
			slog.Warn("usage-analytics: failed to re-enable expired auth in CPA",
				"auth_id", authID,
				"error", errEnable,
				"reset_at", entry.ResetAt.Format(time.RFC3339),
			)
			continue
		}
		if keptNewer {
			continue
		}
	}
	if restored > 0 {
		dirty = true
	}
	if dirty {
		markBanStoreDirty()
		if err := flushBanPersistWorker(); err != nil {
			slog.Warn("usage-analytics: failed to save ban state after restore", "error", err)
		}
	}
	return restored, failed
}

// loadBanState restores persisted bans from disk on register. Unlike
// grok-inspection there is no legacy-plugin migration: usage-analytics owns
// its own bans.json under the data dir.
func loadBanState(cfg pluginConfig) {
	path := banStateFile(cfg)
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return
	}
	if err := activeStore.Load(path); err != nil {
		slog.Warn("usage-analytics: failed to load ban state", "path", path, "error", err)
	}
}

func saveActiveStore() {
	_ = saveActiveStoreErr()
}

func saveActiveStoreErr() error {
	cfg := loadedConfig()
	path := banStateFile(cfg)
	if path == "" {
		return nil
	}
	return activeStore.Save(path)
}

// startBanRestoreLoop runs a background timer so timed bans recover
// without any scheduler capability (CPA built-in routing only).
func startBanRestoreLoop() {
	restoreOnce.Do(func() {
		interval := restoreInterval
		if interval <= 0 {
			interval = 30 * time.Second
		}
		restoreStop = make(chan struct{})
		restoreDone = make(chan struct{})
		go func() {
			defer close(restoreDone)
			// First pass shortly after load (covers expired entries kept on disk).
			select {
			case <-time.After(2 * time.Second):
			case <-restoreStop:
				return
			}
			_, _ = restoreExpiredBans(activeStore, time.Now())
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					// Cooldown restore is independent of autoban_enabled so timed
					// bans still recover when new auto-bans are paused.
					_, _ = restoreExpiredBans(activeStore, time.Now())
				case <-restoreStop:
					return
				}
			}
		}()
	})
}

func stopBanRestoreLoop() {
	restoreStopMu.Lock()
	defer restoreStopMu.Unlock()
	if restoreStop == nil {
		restoreOnce = sync.Once{}
		return
	}
	select {
	case <-restoreStop:
		// already closed
	default:
		close(restoreStop)
	}
	waitRestoreLoopDone(restoreDone)
	restoreStop = nil
	restoreDone = nil
	restoreOnce = sync.Once{}
}

// waitRestoreLoopDone blocks until the restore worker signals completion.
func waitRestoreLoopDone(done <-chan struct{}) {
	if done == nil {
		return
	}
	<-done
}

// banCategoryOf normalizes a stored category/error code into a UI filter chip.
func banCategoryOf(category, errorCode string) string {
	c := strings.ToLower(strings.TrimSpace(category))
	switch c {
	case banCategoryQuota, banCategoryUnauthorized, banCategorySpendingLimit,
		banCategoryPermission, banCategoryManual, banCategoryOther:
		return c
	}
	// Fallback: derive from the error code if category was empty (legacy rows).
	e := strings.ToLower(strings.TrimSpace(errorCode))
	switch {
	case strings.Contains(e, "exhausted") || strings.Contains(e, "rate") || e == "429":
		return banCategoryQuota
	case strings.Contains(e, "spending") || e == "402":
		return banCategorySpendingLimit
	case strings.Contains(e, "permission") || e == "403":
		return banCategoryPermission
	case strings.Contains(e, "unauth") || e == "401":
		return banCategoryUnauthorized
	default:
		return banCategoryOther
	}
}

func banStatus() map[string]any {
	return banStatusPayload(true, 0, 0)
}

func banSummaryStatus() map[string]any {
	return banStatusPayload(false, 0, 0)
}

func banListStatus(limit, offset int) map[string]any {
	return banStatusPayload(true, limit, offset)
}

func banStatusPayload(includeBans bool, limit, offset int) map[string]any {
	now := time.Now()
	items := activeStore.All()
	total := len(items)
	quota := 0
	permission := 0
	spendingLimit := 0
	unauthorized := 0
	manualDisabled := 0
	other := 0
	pending := 0
	unsynced := 0
	for _, entry := range items {
		cat := banCategoryOf(entry.Category, entry.ErrorCode)
		if !entry.ResetAt.After(now) && entry.ResetSource != resetSourceManual {
			pending++
		}
		if !entry.CpaSynced {
			unsynced++
		}
		switch cat {
		case banCategoryQuota:
			quota++
		case banCategoryPermission:
			permission++
		case banCategorySpendingLimit:
			spendingLimit++
		case banCategoryUnauthorized:
			unauthorized++
		case banCategoryManual:
			manualDisabled++
		default:
			other++
		}
	}
	cfg := loadedConfig()
	payload := map[string]any{
		"plugin":                       pluginName,
		"autoban_enabled":              cfg.AutobanEnabled,
		"autoban_on_403":               cfg.AutobanOn403,
		"fallback_hours":               cfg.FallbackHours,
		"persist_state":                cfg.PersistState,
		"management_credential_cached": cpaManagementPasswordOrCached() != "",
		"state_file":                   banStateFile(cfg),
		"count":                        total,
		"quota_count":                  quota,
		"permission_count":             permission,
		"spending_limit_count":         spendingLimit,
		"unauthorized_count":           unauthorized,
		"manual_disabled_count":        manualDisabled,
		"other_count":                  other,
		"pending_restore":              pending,
		"unsynced_count":               unsynced,
	}
	if !includeBans {
		return payload
	}
	if offset < 0 {
		offset = 0
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	if offset > total {
		offset = total
	}
	selected := items[offset:end]
	salt := currentAnalyticsSalt()
	out := make([]map[string]any, 0, len(selected))
	for _, entry := range selected {
		cat := banCategoryOf(entry.Category, entry.ErrorCode)
		isPending := !entry.ResetAt.After(now) && entry.ResetSource != resetSourceManual
		remain := int64(entry.ResetAt.Sub(now).Seconds())
		if remain < 0 {
			remain = 0
		}
		out = append(out, map[string]any{
			"ban_id":            hmacRef("ban", entry.AuthID, salt),
			"auth_ref":          hmacRef("auth", entry.AuthID, salt),
			"provider":          entry.Provider,
			"category":          cat,
			"status_code":       entry.StatusCode,
			"error_code":        entry.ErrorCode,
			"banned_at":         entry.BannedAt.Format(time.RFC3339),
			"reset_at":          entry.ResetAt.Format(time.RFC3339),
			"reset_source":      entry.ResetSource,
			"trace_id":          entry.TraceID,
			"cpa_synced":        entry.CpaSynced,
			"cpa_sync_error":    entry.CpaSyncError,
			"pending_restore":   isPending,
			"remaining_seconds": remain,
		})
	}
	payload["offset"] = offset
	payload["limit"] = limit
	payload["bans"] = out
	return payload
}
