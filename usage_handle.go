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
	st, err := ensureAnalyticsStore()
	if err != nil {
		return false
	}
	cfg := loadedConfig()
	ev := usageRecordToEvent(record, cfg, st.salt, now)
	return st.enqueue(ev)
}
