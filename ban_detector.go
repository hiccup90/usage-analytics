package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"usage-analytics/cpasdk/pluginapi"
)

// detectBan classifies a failed usage record into an auto-disable ban.
//
// Unlike grok-inspection (which is xai-only and keys off provider-specific
// body error codes), usage-analytics is a general-purpose plugin: it covers
// ALL providers and classifies purely by HTTP status:
//
//	429 -> quota          : timed recovery (Retry-After / reset header / fallback)
//	401 -> unauthorized   : permanent (manual_unban)
//	402 -> spending_limit : permanent (manual_unban)
//	403 -> permission     : permanent (manual_unban), EXEMPTS content-safety/moderation
//
// Any other status (or a non-failed record, or missing auth id) is ignored.
func detectBan(record pluginapi.UsageRecord, cfg pluginConfig, now time.Time) (banEntry, bool) {
	if !record.Failed {
		return banEntry{}, false
	}
	authID := strings.TrimSpace(record.AuthID)
	if authID == "" {
		return banEntry{}, false
	}

	provider := normalizeProvider(record.Provider)
	status := record.Failure.StatusCode
	errorCode, _ := parseErrorCode(record.Failure.Body)
	msg := parseErrorMessage(record.Failure.Body)
	headers := record.ResponseHeaders

	var (
		category    string
		resetAt     time.Time
		resetSource string
	)

	switch status {
	case http.StatusTooManyRequests: // 429 — temporary quota/rate window.
		category = banCategoryQuota
		fallback := time.Duration(cfg.FallbackHours) * time.Hour
		if fallback <= 0 {
			fallback = 24 * time.Hour
		}
		resetAt, resetSource = resolveResetAt(headers, now, fallback)
	case http.StatusUnauthorized: // 401 — invalid/expired credentials.
		category = banCategoryUnauthorized
		resetAt = permanentResetAt(now)
		resetSource = resetSourceManual
	case http.StatusPaymentRequired: // 402 — spending limit / billing block.
		category = banCategorySpendingLimit
		resetAt = permanentResetAt(now)
		resetSource = resetSourceManual
	case http.StatusForbidden: // 403 — permission/suspension, but exempt content safety.
		if !cfg.AutobanOn403 {
			return banEntry{}, false
		}
		if isContentSafetyViolation(errorCode, firstNonEmpty(msg, record.Failure.Body)) {
			// Request-level moderation/safety blocks must never disable the account.
			return banEntry{}, false
		}
		category = banCategoryPermission
		resetAt = permanentResetAt(now)
		resetSource = resetSourceManual
	default:
		return banEntry{}, false
	}

	return banEntry{
		AuthID:      authID,
		Provider:    provider,
		Category:    category,
		StatusCode:  status,
		ErrorCode:   safeLabel(errorCode),
		BannedAt:    now,
		ResetAt:     resetAt,
		ResetSource: resetSource,
		TraceID:     safeLabel(firstHeader(headers, "X-Request-Id")),
		CpaSynced:   false,
	}, true
}

// permanentResetAt returns a far-future reset time. Such bans are only lifted
// by an operator manual unban; the restore loop never auto-restores them.
func permanentResetAt(now time.Time) time.Time {
	return now.AddDate(100, 0, 0)
}

// isContentSafetyViolation reports request-level moderation/safety blocks.
// These must never trigger account auto-disable regardless of HTTP status.
func isContentSafetyViolation(code, message string) bool {
	blob := lower(code) + " " + lower(message)
	return containsAny(blob,
		"content violates usage guidelines",
		"violates usage guidelines",
		"usage guidelines",
		"safety_check",
		"safety check",
		"content safety",
		"content policy",
		"content_policy",
		"moderation",
		"policy violation",
		"policy_violation",
		"blocked by safety",
		"prohibited_content",
		"prohibited content",
	)
}

func normalizeProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

// parseErrorCode extracts a body-level error code (best effort, provider-agnostic).
func parseErrorCode(body string) (string, bool) {
	var payload struct {
		Code  string `json:"code"`
		Error struct {
			Code any `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return "", false
	}
	code := strings.TrimSpace(payload.Code)
	if code == "" {
		switch v := payload.Error.Code.(type) {
		case string:
			code = strings.TrimSpace(v)
		case float64:
			code = strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return code, code != ""
}

// parseErrorMessage extracts a human-readable error message (best effort).
func parseErrorMessage(body string) string {
	var payload struct {
		Error   any    `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return ""
	}
	switch v := payload.Error.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		if m, ok := v["message"].(string); ok {
			return strings.TrimSpace(m)
		}
		if m, ok := v["error"].(string); ok {
			return strings.TrimSpace(m)
		}
	}
	return strings.TrimSpace(payload.Message)
}

// resolveResetAt derives a recovery time for timed (429) bans.
func resolveResetAt(headers http.Header, now time.Time, fallback time.Duration) (time.Time, string) {
	for _, name := range []string{
		"X-RateLimit-Reset-Requests",
		"X-RateLimit-Reset-Tokens",
		"X-RateLimit-Reset-At",
		"X-Reset-At",
		"X-RateLimit-Reset",
	} {
		value := firstHeader(headers, name)
		if value == "" {
			continue
		}
		if resetAt, source, ok := parseResetHeader(name, value, now); ok {
			return resetAt, source
		}
	}
	if retryAfter, ok := retryAfterDuration(headers, now); ok {
		return now.Add(retryAfter), "header_relative"
	}
	if dateValue := firstHeader(headers, "Date"); dateValue != "" {
		if responseAt, err := http.ParseTime(dateValue); err == nil &&
			!responseAt.Before(now) && responseAt.Sub(now) <= 5*time.Minute {
			return responseAt.Add(fallback), "date_plus_fallback"
		}
	}
	return now.Add(fallback), "local_plus_fallback"
}

func parseResetHeader(name, value string, now time.Time) (time.Time, string, bool) {
	if parsed, err := time.Parse(time.RFC3339, value); err == nil &&
		!parsed.Before(now) && parsed.Sub(now) <= 5*365*24*time.Hour {
		return parsed, "header_absolute", true
	}
	if duration, err := time.ParseDuration(value); err == nil && duration >= 0 {
		return now.Add(duration), "header_relative", true
	}
	if unix, err := strconv.ParseInt(value, 10, 64); err == nil {
		if parsed, ok := unixResetTime(unix, now); ok {
			return parsed, "header_absolute", true
		}
		// Provider-specific reset headers sometimes contain seconds remaining.
		if unix >= 0 && (strings.HasSuffix(strings.ToLower(name), "-requests") || strings.HasSuffix(strings.ToLower(name), "-tokens") || unix < 7*24*60*60) {
			return now.Add(time.Duration(unix) * time.Second), "header_relative", true
		}
	}
	return time.Time{}, "", false
}

func retryAfterDuration(headers http.Header, now time.Time) (time.Duration, bool) {
	value := firstHeader(headers, "Retry-After")
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second, true
	}
	if retryAt, err := http.ParseTime(value); err == nil && !retryAt.Before(now) {
		return retryAt.Sub(now), true
	}
	return 0, false
}

// unixResetTime accepts Unix seconds or 13-digit milliseconds.
func unixResetTime(unix int64, now time.Time) (time.Time, bool) {
	if unix <= 0 {
		return time.Time{}, false
	}
	var t time.Time
	if unix >= 1_000_000_000_000 {
		t = time.UnixMilli(unix)
	} else {
		t = time.Unix(unix, 0)
	}
	if !t.After(now) {
		return time.Time{}, false
	}
	if t.After(now.AddDate(5, 0, 0)) {
		return time.Time{}, false
	}
	return t, true
}

func firstHeader(headers http.Header, name string) string {
	if headers == nil {
		return ""
	}
	if value := headers.Get(name); value != "" {
		return strings.TrimSpace(value)
	}
	for key, values := range headers {
		if !strings.EqualFold(key, name) || len(values) == 0 {
			continue
		}
		return strings.TrimSpace(values[0])
	}
	return ""
}

func lower(s string) string { return strings.ToLower(s) }

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if n != "" && strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}
