package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type pluginConfig struct {
	DataDir                 string `json:"data_dir"`
	RetentionDays           int    `json:"retention_days"`
	QueueSize               int    `json:"queue_size"`
	FlushIntervalMS         int    `json:"flush_interval_ms"`
	RecentLimit             int    `json:"recent_limit"`
	FailureBodyPreviewBytes int    `json:"failure_body_preview_bytes"`
	StoreResponseHeaders    bool   `json:"store_response_headers"`
	EnableCostEstimate      bool   `json:"enable_cost_estimate"`

	// Auto-disable (429/401/402/403) settings. See ban_detector.go for semantics.
	AutobanEnabled bool `json:"autoban_enabled"`
	AutobanOn403   bool `json:"autoban_on_403"`
	FallbackHours  int  `json:"fallback_hours"`
	PersistState   bool `json:"persist_state"`
}

type lifecycleRequest struct {
	SchemaVersion uint32 `json:"schema_version"`
	ConfigYAML    []byte `json:"config_yaml"`
}

var (
	currentConfig atomic.Value
	lifecycleMu   sync.Mutex
	registered    bool
)

func init() {
	currentConfig.Store(defaultPluginConfig())
}

func defaultPluginConfig() pluginConfig {
	return pluginConfig{
		DataDir:                 defaultDataDir(),
		RetentionDays:           30,
		QueueSize:               8192,
		FlushIntervalMS:         250,
		RecentLimit:             1000,
		FailureBodyPreviewBytes: 512,
		StoreResponseHeaders:    true,
		EnableCostEstimate:      false,
		AutobanEnabled:          false,
		AutobanOn403:            true,
		FallbackHours:           24,
		PersistState:            true,
	}
}

func defaultDataDir() string {
	if dir := strings.TrimSpace(os.Getenv("USAGE_ANALYTICS_DATA_DIR")); dir != "" {
		return dir
	}
	return "/CLIProxyAPI/plugins/data/usage-analytics"
}

func loadedConfig() pluginConfig {
	if cfg, ok := currentConfig.Load().(pluginConfig); ok {
		return cfg
	}
	return defaultPluginConfig()
}

func parseLifecycleConfig(raw []byte) (pluginConfig, error) {
	var req lifecycleRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return pluginConfig{}, err
		}
	}
	return decodeConfig(req.ConfigYAML), nil
}

func decodeConfig(raw []byte) pluginConfig {
	cfg := defaultPluginConfig()
	if len(raw) == 0 {
		return cfg
	}
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.Trim(strings.TrimSpace(parts[1]), `"'`)
		switch key {
		case "data_dir":
			if strings.TrimSpace(value) != "" && strings.TrimSpace(os.Getenv("USAGE_ANALYTICS_DATA_DIR")) == "" {
				cfg.DataDir = strings.TrimSpace(value)
			}
		case "retention_days":
			if n, err := strconv.Atoi(value); err == nil && n >= 1 && n <= 365 {
				cfg.RetentionDays = n
			}
		case "queue_size":
			if n, err := strconv.Atoi(value); err == nil && n >= 1024 && n <= 100000 {
				cfg.QueueSize = n
			}
		case "flush_interval_ms":
			if n, err := strconv.Atoi(value); err == nil && n >= 50 && n <= 10000 {
				cfg.FlushIntervalMS = n
			}
		case "recent_limit":
			if n, err := strconv.Atoi(value); err == nil && n >= 100 && n <= 10000 {
				cfg.RecentLimit = n
			}
		case "failure_body_preview_bytes":
			if n, err := strconv.Atoi(value); err == nil && n >= 0 && n <= 4096 {
				cfg.FailureBodyPreviewBytes = n
			}
		case "store_response_headers":
			if b, err := strconv.ParseBool(value); err == nil {
				cfg.StoreResponseHeaders = b
			}
		case "enable_cost_estimate":
			if b, err := strconv.ParseBool(value); err == nil {
				cfg.EnableCostEstimate = b
			}
		case "autoban_enabled":
			if b, err := strconv.ParseBool(value); err == nil {
				cfg.AutobanEnabled = b
			}
		case "autoban_on_403":
			if b, err := strconv.ParseBool(value); err == nil {
				cfg.AutobanOn403 = b
			}
		case "fallback_hours":
			if n, err := strconv.Atoi(value); err == nil && n >= 1 && n <= 8760 {
				cfg.FallbackHours = n
			}
		case "persist_state":
			if b, err := strconv.ParseBool(value); err == nil {
				cfg.PersistState = b
			}
		}
	}
	cfg.DataDir = filepath.Clean(cfg.DataDir)
	return cfg
}

func registerPlugin(raw []byte) error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	cfg, err := parseLifecycleConfig(raw)
	if err != nil {
		return err
	}
	currentConfig.Store(cfg)
	if registered {
		return reconfigureAnalyticsStore(cfg)
	}
	registered = true
	return startAnalyticsStore(cfg)
}

func reconfigurePlugin(raw []byte) error {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	old := loadedConfig()
	cfg, err := parseLifecycleConfig(raw)
	if err != nil {
		return err
	}
	currentConfig.Store(cfg)
	if !registered {
		return nil
	}
	if err := reconfigureAnalyticsStore(cfg); err != nil {
		return err
	}
	if filepath.Clean(old.DataDir) != filepath.Clean(cfg.DataDir) || old.PersistState != cfg.PersistState {
		if activeStore.Count() == 0 {
			loadBanState(cfg)
		}
		markBanStoreDirty()
	}
	return nil
}

func settingsPayload(cfg pluginConfig) map[string]any {
	return map[string]any{
		"data_dir":                   cfg.DataDir,
		"retention_days":             cfg.RetentionDays,
		"queue_size":                 cfg.QueueSize,
		"flush_interval_ms":          cfg.FlushIntervalMS,
		"recent_limit":               cfg.RecentLimit,
		"failure_body_preview_bytes": cfg.FailureBodyPreviewBytes,
		"store_response_headers":     cfg.StoreResponseHeaders,
		"enable_cost_estimate":       cfg.EnableCostEstimate,
		"autoban_enabled":            cfg.AutobanEnabled,
		"autoban_on_403":             cfg.AutobanOn403,
		"fallback_hours":             cfg.FallbackHours,
		"persist_state":              cfg.PersistState,
	}
}

func updateRuntimeSettings(body map[string]any) pluginConfig {
	cfg := loadedConfig()
	if v, ok := numberFromAny(body["retention_days"]); ok && v >= 1 && v <= 365 {
		cfg.RetentionDays = v
	}
	if v, ok := numberFromAny(body["recent_limit"]); ok && v >= 100 && v <= 10000 {
		cfg.RecentLimit = v
	}
	if v, ok := numberFromAny(body["failure_body_preview_bytes"]); ok && v >= 0 && v <= 4096 {
		cfg.FailureBodyPreviewBytes = v
	}
	if v, ok := body["store_response_headers"].(bool); ok {
		cfg.StoreResponseHeaders = v
	}
	if v, ok := body["enable_cost_estimate"].(bool); ok {
		cfg.EnableCostEstimate = v
	}
	if v, ok := body["autoban_enabled"].(bool); ok {
		cfg.AutobanEnabled = v
	}
	if v, ok := body["autoban_on_403"].(bool); ok {
		cfg.AutobanOn403 = v
	}
	if v, ok := numberFromAny(body["fallback_hours"]); ok && v >= 1 && v <= 8760 {
		cfg.FallbackHours = v
	}
	if v, ok := body["persist_state"].(bool); ok {
		cfg.PersistState = v
	}
	currentConfig.Store(cfg)
	_ = reconfigureAnalyticsStore(cfg)
	return cfg
}

func numberFromAny(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), n == float64(int(n))
	case int:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}

func retentionDuration(cfg pluginConfig) time.Duration {
	return time.Duration(cfg.RetentionDays) * 24 * time.Hour
}
