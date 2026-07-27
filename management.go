package main

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"usage-analytics/cpasdk/pluginapi"
)

func handleOverview(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	events := filterEvents(st.snapshotEvents(), filter)
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":      true,
		"range":   rangePayload(filter),
		"summary": summarize(events),
		"cost":    costUnavailable(),
	})
}

func handleTrends(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	bucket := strings.TrimSpace(firstQueryValue(req, "bucket"))
	if bucket == "auto" || bucket == "" {
		bucket = autoBucket(filter)
	}
	if bucket != "hour" && bucket != "day" {
		return jsonResponse(http.StatusBadRequest, map[string]any{"ok": false, "error": "bucket must be auto, hour, or day"})
	}
	events := filterEvents(st.snapshotEvents(), filter)
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "bucket": bucket, "series": buildTrends(events, bucket)})
}

func handleDimensions(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	dimension := strings.TrimSpace(firstQueryValue(req, "dimension"))
	if dimension == "" {
		dimension = "model"
	}
	sortBy := strings.TrimSpace(firstQueryValue(req, "sort"))
	limit := queryInt(req, "limit", 20, 1, 100)
	events := filterEvents(st.snapshotEvents(), filter)
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "dimension": dimension, "items": buildDimensions(events, dimension, sortBy, limit)})
}

func handleFilters(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	events := filterEvents(st.snapshotEvents(), queryFilter{From: filter.From, To: filter.To})
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "filters": filterOptions(events)})
}

func handleRecent(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	limit := queryInt(req, "limit", 100, 1, 500)
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "items": recentFiltered(st.snapshotRecent(), filter, limit)})
}

func handleProviders(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	sortBy := strings.TrimSpace(firstQueryValue(req, "sort"))
	limit := queryInt(req, "limit", 20, 1, 100)
	events := filterEvents(st.snapshotEvents(), filter)
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":        true,
		"range":     rangePayload(filter),
		"summary":   summarize(events),
		"providers": buildProviderOverview(events, sortBy, limit),
		"cost":      costUnavailable(),
	})
}

func handleCredentials(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	kind := strings.TrimSpace(firstQueryValue(req, "kind"))
	if kind == "" {
		kind = "all"
	}
	if kind != "all" && kind != "api_key" && kind != "auth" {
		return jsonResponse(http.StatusBadRequest, map[string]any{"ok": false, "error": "kind must be all, api_key, or auth"})
	}
	sortBy := strings.TrimSpace(firstQueryValue(req, "sort"))
	limit := queryInt(req, "limit", 50, 1, 100)
	events := filterEvents(st.snapshotEvents(), filter)
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "range": rangePayload(filter), "kind": kind, "items": buildCredentialSummaries(events, kind, sortBy, limit)})
}

func handleFailures(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	limit := queryInt(req, "limit", 20, 1, 100)
	recentLimit := queryInt(req, "recent_limit", 20, 1, 100)
	events := filterEvents(st.snapshotEvents(), filter)
	insights := buildFailureInsights(events, limit, recentLimit)
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":               true,
		"range":            rangePayload(filter),
		"summary":          insights.Summary,
		"failed_summary":   insights.FailedSummary,
		"by_status_code":   insights.ByStatusCode,
		"by_failure_class": insights.ByFailureClass,
		"by_provider":      insights.ByProvider,
		"by_model":         insights.ByModel,
		"recent":           insights.Recent,
	})
}

func handleAlerts(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	opts := alertOptions{
		MinRequests:         int64(queryInt(req, "min_requests", 5, 1, 1000000)),
		FailureRateWarn:     queryFloat(req, "failure_rate_warn", 0.2, 0.01, 1),
		FailureRateCritical: queryFloat(req, "failure_rate_critical", 0.5, 0.01, 1),
		LatencyWarnMS:       queryFloat(req, "latency_warn_ms", 5000, 1, 3600000),
	}
	events := filterEvents(st.snapshotEvents(), filter)
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "range": rangePayload(filter), "thresholds": opts, "alerts": buildAlerts(events, opts)})
}

func handleHeatmap(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	st, err := ensureAnalyticsStore()
	if err != nil {
		return jsonResponse(http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
	}
	filter := parseQueryFilter(req)
	bucket := strings.TrimSpace(firstQueryValue(req, "bucket"))
	if bucket == "" || bucket == "auto" || bucket == "hour" {
		bucket = "hour_of_week"
	}
	if bucket != "hour_of_week" && bucket != "hour_of_day" && bucket != "day" {
		return jsonResponse(http.StatusBadRequest, map[string]any{"ok": false, "error": "bucket must be hour_of_week, hour_of_day, or day"})
	}
	offset := queryInt(req, "tz_offset_min", 0, -1440, 1440)
	events := filterEvents(st.snapshotEvents(), filter)
	payload := buildHeatmap(events, bucket, offset)
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "range": rangePayload(filter), "bucket": payload.Bucket, "timezone": payload.Timezone, "cells": payload.Cells, "max": payload.Max})
}

func parseQueryFilter(req pluginapi.ManagementRequest) queryFilter {
	now := time.Now().UTC()
	from, to := parseRange(req, now)
	return queryFilter{
		From:            from,
		To:              to,
		Search:          strings.TrimSpace(firstQueryValue(req, "q")),
		Provider:        strings.TrimSpace(firstQueryValue(req, "provider")),
		Model:           strings.TrimSpace(firstQueryValue(req, "model")),
		ExecutorType:    strings.TrimSpace(firstQueryValue(req, "executor_type")),
		Alias:           strings.TrimSpace(firstQueryValue(req, "alias")),
		APIKeyRef:       strings.TrimSpace(firstQueryValue(req, "api_key")),
		AuthRef:         strings.TrimSpace(firstQueryValue(req, "auth")),
		AuthType:        strings.TrimSpace(firstQueryValue(req, "auth_type")),
		Source:          strings.TrimSpace(firstQueryValue(req, "source")),
		ReasoningEffort: strings.TrimSpace(firstQueryValue(req, "reasoning_effort")),
		ServiceTier:     strings.TrimSpace(firstQueryValue(req, "service_tier")),
		Status:          strings.TrimSpace(firstQueryValue(req, "status")),
	}
}

func parseRange(req pluginapi.ManagementRequest, now time.Time) (time.Time, time.Time) {
	if fromRaw := firstQueryValue(req, "from"); fromRaw != "" {
		from, errFrom := time.Parse(time.RFC3339, fromRaw)
		to := now
		if toRaw := firstQueryValue(req, "to"); toRaw != "" {
			if parsed, err := time.Parse(time.RFC3339, toRaw); err == nil {
				to = parsed
			}
		}
		if errFrom == nil {
			return from.UTC(), to.UTC()
		}
	}
	rangeName := strings.TrimSpace(firstQueryValue(req, "range"))
	switch rangeName {
	case "today":
		from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return from, now
	case "yesterday":
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		return today.AddDate(0, 0, -1), today.Add(-time.Nanosecond)
	case "7d":
		return now.AddDate(0, 0, -7), now
	case "30d":
		return now.AddDate(0, 0, -30), now
	case "1h":
		return now.Add(-time.Hour), now
	default:
		return now.Add(-24 * time.Hour), now
	}
}

func autoBucket(f queryFilter) string {
	if !f.From.IsZero() && !f.To.IsZero() && f.To.Sub(f.From) > 48*time.Hour {
		return "day"
	}
	return "hour"
}

func rangePayload(f queryFilter) map[string]string {
	return map[string]string{"from": f.From.Format(time.RFC3339), "to": f.To.Format(time.RFC3339)}
}

func costUnavailable() map[string]any {
	return map[string]any{"available": false, "estimated": nil, "currency": "USD", "note": "成本估算在 v0.1.0 中暂未启用。"}
}

func firstQueryValue(req pluginapi.ManagementRequest, key string) string {
	if req.Query == nil {
		return ""
	}
	vals := req.Query[key]
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}

func queryInt(req pluginapi.ManagementRequest, key string, def, min, max int) int {
	v := strings.TrimSpace(firstQueryValue(req, key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		return def
	}
	return n
}

func queryFloat(req pluginapi.ManagementRequest, key string, def, min, max float64) float64 {
	v := strings.TrimSpace(firstQueryValue(req, key))
	if v == "" {
		return def
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n < min || n > max {
		return def
	}
	return n
}
