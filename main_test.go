package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"usage-analytics/cpasdk/pluginapi"
)

func resetTestState(t *testing.T) string {
	t.Helper()
	shutdownAnalyticsStore()
	lifecycleMu.Lock()
	registered = false
	lifecycleMu.Unlock()
	dir := t.TempDir()
	t.Setenv("USAGE_ANALYTICS_DATA_DIR", dir)
	resetBanSubsystem()
	// The shared filtered-events cache is keyed by filter + data generation, so it
	// must be dropped between tests: a fresh store starts at the same generation
	// and would otherwise serve the previous test's rows.
	resetFilteredEventsCache()
	currentConfig.Store(defaultPluginConfig())
	return dir
}

func TestPluginRegisterAndManagementRoutes(t *testing.T) {
	resetTestState(t)
	raw, err := handleMethod("plugin.register", nil)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	body := string(raw)
	for _, want := range []string{"usage-analytics", "\"usage_plugin\":true", "\"management_api\":true", "\"scheduler\":false"} {
		if !strings.Contains(body, want) {
			t.Fatalf("registration missing %q in %s", want, body)
		}
	}
	raw, err = handleMethod("management.register", nil)
	if err != nil {
		t.Fatalf("management.register: %v", err)
	}
	body = string(raw)
	for _, want := range []string{"/plugins/usage-analytics/status", "/plugins/usage-analytics/overview", "/plugins/usage-analytics/providers", "/plugins/usage-analytics/credentials", "/plugins/usage-analytics/failures", "/plugins/usage-analytics/alerts", "/plugins/usage-analytics/heatmap", "/dashboard"} {
		if !strings.Contains(body, want) {
			t.Fatalf("management registration missing %q in %s", want, body)
		}
	}
}

func TestResourcePageContainsDashboardMarkers(t *testing.T) {
	resetTestState(t)
	resp := dispatchManagement(pluginapi.ManagementRequest{Method: http.MethodGet, Path: "/v0/resource/plugins/usage-analytics/dashboard"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	body := string(resp.Body)
	for _, want := range []string{"用量分析", "const BASE = \"/v0/resource/plugins/usage-analytics/api\"", "请求数", "最近请求", "用量趋势总览"} {
		if !strings.Contains(body, want) {
			t.Fatalf("page missing %q", want)
		}
	}
	for _, secret := range []string{"Authorization", "Cookie", "sk-"} {
		if strings.Contains(body, secret) {
			t.Fatalf("page should not contain sensitive marker %q", secret)
		}
	}
}

func TestHandleUsageInvalidJSONReturnsOK(t *testing.T) {
	resetTestState(t)
	raw, err := handleMethod("usage.handle", []byte(`{not-json`))
	if err != nil {
		t.Fatalf("usage.handle returned error: %v", err)
	}
	if !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("usage.handle did not return ok envelope: %s", raw)
	}
}

func TestUsageRecordStoredRedactedAndAggregated(t *testing.T) {
	dir := resetTestState(t)
	cfg := defaultPluginConfig()
	cfg.FlushIntervalMS = 50
	currentConfig.Store(cfg)
	if err := startAnalyticsStore(cfg); err != nil {
		t.Fatalf("start store: %v", err)
	}
	now := time.Now().UTC()
	record := pluginapi.UsageRecord{
		Provider:    "openai",
		Model:       "gpt-test",
		APIKey:      "sk-test-secret-should-not-leak",
		AuthID:      "auth-secret-should-not-leak",
		AuthIndex:   "3",
		AuthType:    "oauth",
		Source:      "unit-test",
		RequestedAt: now,
		Latency:     1200 * time.Millisecond,
		Detail:      pluginapi.UsageDetail{InputTokens: 100, OutputTokens: 20, CachedTokens: 30, TotalTokens: 120},
		ResponseHeaders: http.Header{
			"X-Request-Id":  []string{"req-1"},
			"Authorization": []string{"Bearer should-not-leak"},
			"Cookie":        []string{"session=should-not-leak"},
		},
	}
	if !handleUsageRecord(record, now) {
		t.Fatal("usage record was not accepted")
	}
	shutdownAnalyticsStore()
	rawFile := readAllTestFiles(t, dir)
	for _, secret := range []string{"sk-test-secret-should-not-leak", "auth-secret-should-not-leak", "Bearer should-not-leak", "session=should-not-leak"} {
		if strings.Contains(rawFile, secret) {
			t.Fatalf("secret leaked to disk: %q in %s", secret, rawFile)
		}
	}
	if !strings.Contains(rawFile, "key:") || !strings.Contains(rawFile, "auth:") {
		t.Fatalf("expected hashed refs in file: %s", rawFile)
	}
	if err := startAnalyticsStore(cfg); err != nil {
		t.Fatalf("restart store: %v", err)
	}
	req := pluginapi.ManagementRequest{Method: http.MethodGet, Path: "/v0/management/plugins/usage-analytics/overview", Query: url.Values{"range": []string{"30d"}}}
	resp := dispatchManagement(req)
	body := string(resp.Body)
	if !strings.Contains(body, `"requests":1`) || !strings.Contains(body, `"total_tokens":120`) {
		t.Fatalf("overview not aggregated: %s", body)
	}
	for _, secret := range []string{"sk-test-secret-should-not-leak", "auth-secret-should-not-leak"} {
		if strings.Contains(body, secret) {
			t.Fatalf("secret leaked to API response: %q", secret)
		}
	}
}

func TestResourceAPIUsesDashboardReadableRoutes(t *testing.T) {
	resetTestState(t)
	seedUsageRecords(t, pluginapi.UsageRecord{
		Provider:    "openai",
		Model:       "gpt-resource",
		APIKey:      "resource-secret-key-never-leak",
		AuthID:      "resource-auth-secret-never-leak",
		RequestedAt: time.Now().UTC(),
		Detail:      pluginapi.UsageDetail{InputTokens: 7, OutputTokens: 5, TotalTokens: 12},
	})

	resp := dispatchManagement(pluginapi.ManagementRequest{Method: http.MethodGet, Path: "/v0/resource/plugins/usage-analytics/api/overview?range=30d"})
	payload := decodeJSONResponse(t, resp)
	if ok, _ := payload["ok"].(bool); !ok {
		t.Fatalf("resource api returned ok=false: %#v", payload)
	}
	summary := mapField(t, payload, "summary")
	if numberField(t, summary, "requests") != 1 || numberField(t, summary, "total_tokens") != 12 {
		t.Fatalf("resource api overview not aggregated: %#v", payload)
	}
	for _, secret := range []string{"resource-secret-key-never-leak", "resource-auth-secret-never-leak"} {
		if strings.Contains(string(resp.Body), secret) {
			t.Fatalf("secret leaked from resource api: %q in %s", secret, resp.Body)
		}
	}
}

func TestNewManagementEndpointsAggregateAndRedact(t *testing.T) {
	resetTestState(t)
	now := time.Now().UTC().Truncate(time.Hour)
	seedUsageRecords(t,
		pluginapi.UsageRecord{
			Provider:        "openai",
			ExecutorType:    "proxy",
			Model:           "gpt-test",
			Alias:           "fast-model",
			APIKey:          "sk-live-secret-never-leak-0001",
			AuthID:          "auth-primary-secret-never-leak",
			AuthIndex:       "1",
			AuthType:        "oauth",
			Source:          "unit-test",
			ReasoningEffort: "medium",
			ServiceTier:     "default",
			RequestedAt:     now.Add(-2 * time.Hour),
			Latency:         100 * time.Millisecond,
			TTFT:            20 * time.Millisecond,
			Detail:          pluginapi.UsageDetail{InputTokens: 100, OutputTokens: 50, TotalTokens: 150},
		},
		pluginapi.UsageRecord{
			Provider:        "openai",
			ExecutorType:    "proxy",
			Model:           "gpt-test",
			Alias:           "fast-model",
			APIKey:          "sk-live-secret-never-leak-0001",
			AuthID:          "auth-primary-secret-never-leak",
			AuthIndex:       "1",
			AuthType:        "oauth",
			Source:          "unit-test",
			ReasoningEffort: "medium",
			ServiceTier:     "default",
			RequestedAt:     now.Add(-1 * time.Hour),
			Latency:         200 * time.Millisecond,
			TTFT:            40 * time.Millisecond,
			Failed:          true,
			Failure:         pluginapi.UsageFailure{StatusCode: 429, Body: `{"error":"rate limit","Authorization":"Bearer raw-token-never-leak","Cookie":"sid=raw-cookie-never-leak"}`},
			Detail:          pluginapi.UsageDetail{InputTokens: 20, OutputTokens: 10, TotalTokens: 30},
		},
		pluginapi.UsageRecord{
			Provider:    "openai",
			Model:       "gpt-test",
			APIKey:      "sk-live-secret-never-leak-0001",
			AuthID:      "auth-primary-secret-never-leak",
			AuthIndex:   "1",
			AuthType:    "oauth",
			Source:      "unit-test",
			RequestedAt: now.Add(-30 * time.Minute),
			Latency:     300 * time.Millisecond,
			Failed:      true,
			Failure:     pluginapi.UsageFailure{StatusCode: 429, Body: "too many requests for sk-live-secret-never-leak-0001"},
			Detail:      pluginapi.UsageDetail{InputTokens: 25, OutputTokens: 5, TotalTokens: 30},
		},
		pluginapi.UsageRecord{
			Provider:    "anthropic",
			Model:       "claude-test",
			APIKey:      "sk-other-secret-never-leak-0002",
			AuthID:      "auth-secondary-secret-never-leak",
			AuthIndex:   "2",
			AuthType:    "api_key",
			Source:      "unit-test",
			RequestedAt: now.Add(-45 * time.Minute),
			Latency:     150 * time.Millisecond,
			Detail:      pluginapi.UsageDetail{InputTokens: 40, OutputTokens: 20, TotalTokens: 60},
		},
	)

	providersResp := requestJSON(t, "/v0/management/plugins/usage-analytics/providers", url.Values{"range": []string{"30d"}, "limit": []string{"10"}})
	providers := sliceField(t, providersResp, "providers")
	openai := findMapByString(t, providers, "provider", "openai")
	if numberField(t, openai, "requests") != 3 || numberField(t, openai, "failed") != 2 {
		t.Fatalf("unexpected openai provider aggregate: %#v", openai)
	}
	if numberField(t, openai, "success_rate") < 0.32 || numberField(t, openai, "success_rate") > 0.34 {
		t.Fatalf("unexpected openai success rate: %#v", openai)
	}
	if len(sliceField(t, openai, "models")) == 0 || len(sliceField(t, openai, "keys")) == 0 || len(sliceField(t, openai, "credentials")) == 0 {
		t.Fatalf("provider overview missing nested top lists: %#v", openai)
	}

	credentialsResponse := dispatchManagement(pluginapi.ManagementRequest{Method: http.MethodGet, Path: "/v0/management/plugins/usage-analytics/credentials", Query: url.Values{"range": []string{"30d"}, "kind": []string{"all"}, "limit": []string{"10"}}})
	credentialsResp := decodeJSONResponse(t, credentialsResponse)
	credentialsBody := string(credentialsResponse.Body)
	assertNoSensitiveLeak(t, credentialsBody)
	items := sliceField(t, credentialsResp, "items")
	keyItem := findMapByString(t, items, "kind", "api_key")
	if !strings.HasPrefix(stringField(t, keyItem, "label"), "key:") || numberField(t, keyItem, "requests") != 3 {
		t.Fatalf("unexpected api key credential aggregate: %#v", keyItem)
	}
	authItem := findMapByString(t, items, "label", "auth #1")
	if stringField(t, authItem, "auth_index") != "1" || numberField(t, authItem, "requests") != 3 {
		t.Fatalf("unexpected auth credential aggregate: %#v", authItem)
	}

	failuresResponse := dispatchManagement(pluginapi.ManagementRequest{Method: http.MethodGet, Path: "/v0/management/plugins/usage-analytics/failures", Query: url.Values{"range": []string{"30d"}, "limit": []string{"10"}, "recent_limit": []string{"10"}}})
	failuresResp := decodeJSONResponse(t, failuresResponse)
	assertNoSensitiveLeak(t, string(failuresResponse.Body))
	status429 := findMapByNumber(t, sliceField(t, failuresResp, "by_status_code"), "status_code", 429)
	if numberField(t, status429, "failed") != 2 {
		t.Fatalf("unexpected status summary: %#v", status429)
	}
	rateLimited := findMapByString(t, sliceField(t, failuresResp, "by_failure_class"), "failure_class", "rate_limited")
	if numberField(t, rateLimited, "failed") != 2 || len(sliceField(t, rateLimited, "examples")) == 0 {
		t.Fatalf("unexpected failure class summary: %#v", rateLimited)
	}
	if len(sliceField(t, failuresResp, "recent")) != 2 {
		t.Fatalf("unexpected recent failures: %#v", failuresResp["recent"])
	}

	alertsResp := requestJSON(t, "/v0/management/plugins/usage-analytics/alerts", url.Values{"range": []string{"30d"}, "min_requests": []string{"2"}, "failure_rate_warn": []string{"0.5"}, "failure_rate_critical": []string{"0.9"}})
	alerts := sliceField(t, alertsResp, "alerts")
	repeated429 := findMapByString(t, alerts, "type", "repeated_status_code")
	if numberField(t, repeated429, "status_code") != 429 || stringField(t, repeated429, "severity") != "critical" {
		t.Fatalf("unexpected repeated status alert: %#v", repeated429)
	}
	highFailure := findMapByString(t, alerts, "type", "high_failure_rate")
	if stringField(t, highFailure, "severity") != "warning" {
		t.Fatalf("unexpected high failure alert: %#v", highFailure)
	}

	heatmapResp := requestJSON(t, "/v0/management/plugins/usage-analytics/heatmap", url.Values{"range": []string{"30d"}, "bucket": []string{"hour_of_week"}, "tz_offset_min": []string{"0"}})
	cells := sliceField(t, heatmapResp, "cells")
	var requests float64
	for _, cell := range cells {
		requests += numberField(t, cell.(map[string]any), "requests")
	}
	if requests != 4 {
		t.Fatalf("unexpected heatmap request total: got %v cells=%#v", requests, cells)
	}
	max := mapField(t, heatmapResp, "max")
	if numberField(t, max, "requests") <= 0 {
		t.Fatalf("unexpected heatmap max: %#v", max)
	}
}

func TestNewManagementEndpointsReturnEmptyPayloads(t *testing.T) {
	resetTestState(t)
	cases := []struct {
		path  string
		query url.Values
		field string
	}{
		{path: "/v0/management/plugins/usage-analytics/providers", query: url.Values{"range": []string{"30d"}}, field: "providers"},
		{path: "/v0/management/plugins/usage-analytics/credentials", query: url.Values{"range": []string{"30d"}, "kind": []string{"all"}}, field: "items"},
		{path: "/v0/management/plugins/usage-analytics/failures", query: url.Values{"range": []string{"30d"}}, field: "recent"},
		{path: "/v0/management/plugins/usage-analytics/alerts", query: url.Values{"range": []string{"30d"}}, field: "alerts"},
		{path: "/v0/management/plugins/usage-analytics/heatmap", query: url.Values{"range": []string{"30d"}, "bucket": []string{"hour_of_week"}}, field: "cells"},
	}
	for _, tc := range cases {
		payload := requestJSON(t, tc.path, tc.query)
		if ok, _ := payload["ok"].(bool); !ok {
			t.Fatalf("%s returned ok=false: %#v", tc.path, payload)
		}
		if items := sliceField(t, payload, tc.field); len(items) != 0 {
			t.Fatalf("%s expected empty %s, got %#v", tc.path, tc.field, items)
		}
	}
}

func seedUsageRecords(t *testing.T, records ...pluginapi.UsageRecord) {
	t.Helper()
	st, err := ensureAnalyticsStore()
	if err != nil {
		t.Fatalf("ensure store: %v", err)
	}
	cfg := loadedConfig()
	now := time.Now().UTC()
	events := make([]usageEvent, 0, len(records))
	for _, record := range records {
		events = append(events, usageRecordToEvent(record, cfg, st.salt, now))
	}
	st.addEvents(events)
}

func requestJSON(t *testing.T, path string, query url.Values) map[string]any {
	t.Helper()
	return decodeJSONResponse(t, dispatchManagement(pluginapi.ManagementRequest{Method: http.MethodGet, Path: path, Query: query}))
}

func decodeJSONResponse(t *testing.T, resp pluginapi.ManagementResponse) map[string]any {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.StatusCode, resp.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		t.Fatalf("decode json response: %v body=%s", err, resp.Body)
	}
	return out
}

func assertNoSensitiveLeak(t *testing.T, body string) {
	t.Helper()
	for _, secret := range []string{"sk-live-secret-never-leak", "sk-other-secret-never-leak", "auth-primary-secret-never-leak", "auth-secondary-secret-never-leak", "Bearer raw-token-never-leak", "raw-token-never-leak", "raw-cookie-never-leak", "Authorization", "Cookie"} {
		if strings.Contains(body, secret) {
			t.Fatalf("sensitive marker leaked: %q in %s", secret, body)
		}
	}
}

func sliceField(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	items, ok := m[key].([]any)
	if !ok {
		t.Fatalf("field %q is not an array in %#v", key, m)
	}
	return items
}

func mapField(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	item, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("field %q is not an object in %#v", key, m)
	}
	return item
}

func numberField(t *testing.T, m map[string]any, key string) float64 {
	t.Helper()
	v, ok := m[key].(float64)
	if !ok {
		t.Fatalf("field %q is not a number in %#v", key, m)
	}
	return v
}

func stringField(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v, ok := m[key].(string)
	if !ok {
		t.Fatalf("field %q is not a string in %#v", key, m)
	}
	return v
}

func findMapByString(t *testing.T, items []any, key, value string) map[string]any {
	t.Helper()
	for _, raw := range items {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("item is not an object: %#v", raw)
		}
		if got, _ := m[key].(string); got == value {
			return m
		}
	}
	t.Fatalf("missing item with %s=%q in %#v", key, value, items)
	return nil
}

func findMapByNumber(t *testing.T, items []any, key string, value float64) map[string]any {
	t.Helper()
	for _, raw := range items {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("item is not an object: %#v", raw)
		}
		if got, _ := m[key].(float64); got == value {
			return m
		}
	}
	t.Fatalf("missing item with %s=%v in %#v", key, value, items)
	return nil
}

func readAllTestFiles(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	entries, err := os.ReadDir(dir + "/events")
	if err != nil {
		t.Fatalf("read events dir: %v", err)
	}
	for _, ent := range entries {
		raw, err := os.ReadFile(dir + "/events/" + ent.Name())
		if err != nil {
			t.Fatalf("read event file: %v", err)
		}
		b.Write(raw)
	}
	return b.String()
}
