package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"usage-analytics/cpasdk/pluginapi"
)

var secretLikePattern = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+\-/=]+|(sk-[A-Za-z0-9_\-]{12,})|((authorization|cookie|x-api-key|api-key)\s*[:=]\s*)[^\s,;]+`)

func loadOrCreateSalt(dataDir string) ([]byte, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "salt")
	if raw, err := os.ReadFile(path); err == nil {
		decoded, errHex := hex.DecodeString(strings.TrimSpace(string(raw)))
		if errHex == nil && len(decoded) >= 16 {
			return decoded, nil
		}
	}
	salt := make([]byte, 32)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return salt, os.WriteFile(path, []byte(hex.EncodeToString(salt)), 0o600)
}

func hmacRef(prefix, value string, salt []byte) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	mac := hmac.New(sha256.New, salt)
	_, _ = mac.Write([]byte(value))
	return prefix + ":" + hex.EncodeToString(mac.Sum(nil))[:12]
}

func usageRecordToEvent(record pluginapi.UsageRecord, cfg pluginConfig, salt []byte, now time.Time) usageEvent {
	requestedAt := record.RequestedAt
	if requestedAt.IsZero() {
		requestedAt = now
	}
	status := "success"
	if record.Failed {
		status = "failed"
	}
	total := record.Detail.TotalTokens
	if total == 0 {
		total = record.Detail.InputTokens + record.Detail.OutputTokens + record.Detail.ReasoningTokens
	}
	failurePreview := ""
	failureClass := ""
	if record.Failed {
		failureClass = classifyFailure(record.Failure.StatusCode, record.Failure.Body)
		failurePreview = sanitizePreview(record.Failure.Body, cfg.FailureBodyPreviewBytes)
	}
	authRef := hmacRef("auth", firstNonEmpty(record.AuthID, record.AuthIndex), salt)
	return usageEvent{
		Schema:              1,
		ID:                  eventID(requestedAt, record),
		RequestedAt:         requestedAt.UTC(),
		Provider:            safeLabel(record.Provider),
		ExecutorType:        safeLabel(record.ExecutorType),
		Model:               safeLabel(record.Model),
		Alias:               safeLabel(record.Alias),
		APIKeyRef:           hmacRef("key", record.APIKey, salt),
		AuthRef:             authRef,
		AuthIndex:           safeLabel(record.AuthIndex),
		AuthType:            safeLabel(record.AuthType),
		Source:              safeLabel(record.Source),
		ReasoningEffort:     safeLabel(record.ReasoningEffort),
		ServiceTier:         safeLabel(record.ServiceTier),
		Status:              status,
		Failed:              record.Failed,
		StatusCode:          record.Failure.StatusCode,
		FailureClass:        failureClass,
		FailurePreview:      failurePreview,
		LatencyMS:           durationMS(record.Latency),
		TTFTMS:              durationMS(record.TTFT),
		InputTokens:         nonNegative(record.Detail.InputTokens),
		OutputTokens:        nonNegative(record.Detail.OutputTokens),
		ReasoningTokens:     nonNegative(record.Detail.ReasoningTokens),
		CachedTokens:        nonNegative(record.Detail.CachedTokens),
		CacheReadTokens:     nonNegative(record.Detail.CacheReadTokens),
		CacheCreationTokens: nonNegative(record.Detail.CacheCreationTokens),
		TotalTokens:         nonNegative(total),
		ResponseHeaders:     sanitizeHeaders(record.ResponseHeaders, cfg.StoreResponseHeaders),
	}
}

func eventID(ts time.Time, record pluginapi.UsageRecord) string {
	seed := ts.UTC().Format(time.RFC3339Nano) + "|" + record.Provider + "|" + record.Model + "|" + record.AuthID + "|" + record.APIKey
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])[:20]
}

func durationMS(d time.Duration) int64 {
	if d < 0 {
		return 0
	}
	return d.Milliseconds()
}

func nonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func safeLabel(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 160 {
		v = v[:160]
	}
	return sanitizeInline(v)
}

func sanitizeInline(s string) string {
	return secretLikePattern.ReplaceAllStringFunc(s, func(m string) string {
		lower := strings.ToLower(m)
		switch {
		case strings.HasPrefix(lower, "bearer "):
			return "Bearer [REDACTED]"
		case strings.HasPrefix(lower, "sk-"):
			return "[REDACTED]"
		default:
			if i := strings.IndexAny(m, ":="); i >= 0 {
				return m[:i+1] + "[REDACTED]"
			}
			return "[REDACTED]"
		}
	})
}

func sanitizePreview(body string, limit int) string {
	if limit <= 0 || strings.TrimSpace(body) == "" {
		return ""
	}
	var decoded any
	if json.Unmarshal([]byte(body), &decoded) == nil {
		redactJSON(decoded)
		if raw, err := json.Marshal(decoded); err == nil {
			body = string(raw)
		}
	}
	body = sanitizeInline(body)
	body = strings.ReplaceAll(body, "\n", " ")
	body = strings.ReplaceAll(body, "\r", " ")
	if len(body) > limit {
		body = body[:limit] + "…"
	}
	return body
}

func redactJSON(v any) {
	switch x := v.(type) {
	case map[string]any:
		redacted := false
		for k, val := range x {
			if isSensitiveKey(k) {
				delete(x, k)
				redacted = true
				continue
			}
			redactJSON(val)
		}
		if redacted {
			x["redacted_field"] = "[REDACTED]"
		}
	case []any:
		for _, val := range x {
			redactJSON(val)
		}
	}
}

func isSensitiveKey(k string) bool {
	k = strings.ToLower(strings.TrimSpace(k))
	return strings.Contains(k, "token") || strings.Contains(k, "secret") || strings.Contains(k, "cookie") || strings.Contains(k, "password") || strings.Contains(k, "authorization") || k == "key" || strings.Contains(k, "api_key") || strings.Contains(k, "apikey")
}

func sanitizeHeaders(headers http.Header, keep bool) map[string]string {
	if !keep || len(headers) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, vals := range headers {
		name := strings.ToLower(strings.TrimSpace(k))
		if !allowedHeader(name) || len(vals) == 0 {
			continue
		}
		v := sanitizeInline(strings.TrimSpace(vals[0]))
		if len(v) > 256 {
			v = v[:256] + "…"
		}
		out[name] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func allowedHeader(name string) bool {
	if isSensitiveKey(name) || strings.Contains(name, "key") {
		return false
	}
	switch name {
	case "x-request-id", "request-id", "openai-request-id", "cf-ray", "retry-after", "openai-processing-ms":
		return true
	}
	return strings.Contains(name, "ratelimit") || strings.Contains(name, "rate-limit")
}

func classifyFailure(status int, body string) string {
	blob := strings.ToLower(body)
	switch {
	case status == 401 || strings.Contains(blob, "unauthorized") || strings.Contains(blob, "invalid token"):
		return "unauthorized"
	case status == 429 || strings.Contains(blob, "rate limit") || strings.Contains(blob, "too many requests"):
		return "rate_limited"
	case status == 402:
		return "payment_required"
	case status == 403:
		return "forbidden"
	case status >= 500:
		return "upstream_error"
	case status >= 400:
		return "client_error"
	case status > 0:
		return "http_error"
	default:
		return "failed"
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
