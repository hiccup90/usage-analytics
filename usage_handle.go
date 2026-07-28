package main

import (
	"encoding/json"
	"time"

	"usage-analytics/cpasdk/pluginabi"
	"usage-analytics/cpasdk/pluginapi"
)

func handlePluginMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodUsageHandle:
		return handleUsage(request)
	default:
		return nil, nil
	}
}

func handleUsage(raw []byte) ([]byte, error) {
	var record pluginapi.UsageRecord
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &record); err != nil {
			return okEnvelope(map[string]any{})
		}
	}
	_ = handleUsageRecord(record, time.Now())
	return okEnvelope(map[string]any{})
}

func handleUsageRecord(record pluginapi.UsageRecord, now time.Time) bool {
	cfg := loadedConfig()
	// Auto-disable runs first but stays non-blocking: it only mutates the local
	// ban store + enqueues a bounded background PATCH. No inline CPA call/disk here,
	// so the single-threaded CPA Usage Manager is never stalled.
	maybeAutoban(record, cfg, now)

	st, err := ensureAnalyticsStore()
	if err != nil {
		return false
	}
	ev := usageRecordToEvent(record, cfg, st.salt, now)
	return st.enqueue(ev)
}
