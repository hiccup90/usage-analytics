package main

import "time"

type usageEvent struct {
	Schema              int               `json:"schema"`
	ID                  string            `json:"id"`
	RequestedAt         time.Time         `json:"requested_at"`
	Provider            string            `json:"provider,omitempty"`
	ExecutorType        string            `json:"executor_type,omitempty"`
	Model               string            `json:"model,omitempty"`
	Alias               string            `json:"alias,omitempty"`
	APIKeyRef           string            `json:"api_key_ref,omitempty"`
	AuthRef             string            `json:"auth_ref,omitempty"`
	AuthIndex           string            `json:"auth_index,omitempty"`
	AuthType            string            `json:"auth_type,omitempty"`
	Source              string            `json:"source,omitempty"`
	ReasoningEffort     string            `json:"reasoning_effort,omitempty"`
	ServiceTier         string            `json:"service_tier,omitempty"`
	Status              string            `json:"status"`
	Failed              bool              `json:"failed"`
	StatusCode          int               `json:"status_code,omitempty"`
	FailureClass        string            `json:"failure_class,omitempty"`
	FailurePreview      string            `json:"failure_preview,omitempty"`
	LatencyMS           int64             `json:"latency_ms,omitempty"`
	TTFTMS              int64             `json:"ttft_ms,omitempty"`
	InputTokens         int64             `json:"input_tokens,omitempty"`
	OutputTokens        int64             `json:"output_tokens,omitempty"`
	ReasoningTokens     int64             `json:"reasoning_tokens,omitempty"`
	CachedTokens        int64             `json:"cached_tokens,omitempty"`
	CacheReadTokens     int64             `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int64             `json:"cache_creation_tokens,omitempty"`
	TotalTokens         int64             `json:"total_tokens,omitempty"`
	ResponseHeaders     map[string]string `json:"response_headers,omitempty"`
}

type queryFilter struct {
	From            time.Time
	To              time.Time
	Search          string
	Provider        string
	Model           string
	ExecutorType    string
	Alias           string
	APIKeyRef       string
	AuthRef         string
	AuthType        string
	Source          string
	ReasoningEffort string
	ServiceTier     string
	Status          string
}

type metricSummary struct {
	Requests            int64   `json:"requests"`
	Success             int64   `json:"success"`
	Failed              int64   `json:"failed"`
	SuccessRate         float64 `json:"success_rate"`
	FailureRate         float64 `json:"failure_rate"`
	InputTokens         int64   `json:"input_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	ReasoningTokens     int64   `json:"reasoning_tokens"`
	CachedTokens        int64   `json:"cached_tokens"`
	CacheReadTokens     int64   `json:"cache_read_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	AvgLatencyMS        float64 `json:"avg_latency_ms"`
	AvgTTFTMS           float64 `json:"avg_ttft_ms"`
	latencyTotal        int64
	ttftTotal           int64
}

type trendPoint struct {
	TS                  time.Time `json:"ts"`
	Requests            int64     `json:"requests"`
	Success             int64     `json:"success"`
	Failed              int64     `json:"failed"`
	InputTokens         int64     `json:"input_tokens"`
	OutputTokens        int64     `json:"output_tokens"`
	ReasoningTokens     int64     `json:"reasoning_tokens"`
	CachedTokens        int64     `json:"cached_tokens"`
	CacheReadTokens     int64     `json:"cache_read_tokens"`
	CacheCreationTokens int64     `json:"cache_creation_tokens"`
	TotalTokens         int64     `json:"total_tokens"`
	AvgLatencyMS        float64   `json:"avg_latency_ms"`
	AvgTTFTMS           float64   `json:"avg_ttft_ms"`
	latencyTotal        int64
	ttftTotal           int64
}

type dimensionItem struct {
	Key          string  `json:"key"`
	Label        string  `json:"label"`
	Requests     int64   `json:"requests"`
	Success      int64   `json:"success"`
	Failed       int64   `json:"failed"`
	FailureRate  float64 `json:"failure_rate"`
	TotalTokens  int64   `json:"total_tokens"`
	AvgLatencyMS float64 `json:"avg_latency_ms"`
	latencyTotal int64
}

type providerOverviewItem struct {
	Provider  string          `json:"provider"`
	Label     string          `json:"label"`
	FirstSeen time.Time       `json:"first_seen,omitempty"`
	LastSeen  time.Time       `json:"last_seen,omitempty"`
	Models    []dimensionItem `json:"models"`
	Keys      []dimensionItem `json:"keys"`
	Auths     []dimensionItem `json:"credentials"`
	metricSummary
}

type credentialSummaryItem struct {
	ID             string                `json:"id"`
	Kind           string                `json:"kind"`
	Ref            string                `json:"ref"`
	Label          string                `json:"label"`
	APIKeyRef      string                `json:"api_key_ref,omitempty"`
	AuthRef        string                `json:"auth_ref,omitempty"`
	AuthIndex      string                `json:"auth_index,omitempty"`
	AuthType       string                `json:"auth_type,omitempty"`
	Provider       string                `json:"provider,omitempty"`
	Source         string                `json:"source,omitempty"`
	FirstSeen      time.Time             `json:"first_seen,omitempty"`
	LastSeen       time.Time             `json:"last_seen,omitempty"`
	LastStatus     string                `json:"last_status,omitempty"`
	LastStatusCode int                   `json:"last_status_code,omitempty"`
	Models         []dimensionItem       `json:"models"`
	FailureClasses []failureClassSummary `json:"failure_classes"`
	metricSummary
}

type failureInsights struct {
	Summary        metricSummary         `json:"summary"`
	FailedSummary  metricSummary         `json:"failed_summary"`
	ByStatusCode   []statusCodeSummary   `json:"by_status_code"`
	ByFailureClass []failureClassSummary `json:"by_failure_class"`
	ByProvider     []dimensionItem       `json:"by_provider"`
	ByModel        []dimensionItem       `json:"by_model"`
	Recent         []usageEvent          `json:"recent"`
}

type statusCodeSummary struct {
	StatusCode     int       `json:"status_code"`
	Failed         int64     `json:"failed"`
	RateOfFailures float64   `json:"rate_of_failures"`
	LastSeen       time.Time `json:"last_seen,omitempty"`
}

type failureClassSummary struct {
	FailureClass   string          `json:"failure_class"`
	Failed         int64           `json:"failed"`
	RateOfFailures float64         `json:"rate_of_failures,omitempty"`
	LastSeen       time.Time       `json:"last_seen,omitempty"`
	Examples       []failureSample `json:"examples,omitempty"`
}

type failureSample struct {
	RequestedAt    time.Time `json:"requested_at"`
	Provider       string    `json:"provider,omitempty"`
	Model          string    `json:"model,omitempty"`
	APIKeyRef      string    `json:"api_key_ref,omitempty"`
	AuthRef        string    `json:"auth_ref,omitempty"`
	AuthIndex      string    `json:"auth_index,omitempty"`
	AuthType       string    `json:"auth_type,omitempty"`
	StatusCode     int       `json:"status_code,omitempty"`
	FailureClass   string    `json:"failure_class,omitempty"`
	FailurePreview string    `json:"failure_preview,omitempty"`
	LatencyMS      int64     `json:"latency_ms,omitempty"`
	TTFTMS         int64     `json:"ttft_ms,omitempty"`
}

type alertOptions struct {
	MinRequests         int64   `json:"min_requests"`
	FailureRateWarn     float64 `json:"failure_rate_warn"`
	FailureRateCritical float64 `json:"failure_rate_critical"`
	LatencyWarnMS       float64 `json:"latency_warn_ms"`
}

type alertItem struct {
	ID           string    `json:"id"`
	Severity     string    `json:"severity"`
	Type         string    `json:"type"`
	Dimension    string    `json:"dimension"`
	Key          string    `json:"key"`
	Title        string    `json:"title"`
	Message      string    `json:"message"`
	Requests     int64     `json:"requests"`
	Failed       int64     `json:"failed"`
	FailureRate  float64   `json:"failure_rate,omitempty"`
	AvgLatencyMS float64   `json:"avg_latency_ms,omitempty"`
	StatusCode   int       `json:"status_code,omitempty"`
	LastSeen     time.Time `json:"last_seen,omitempty"`
}

type heatmapPayload struct {
	Bucket   string         `json:"bucket"`
	Timezone map[string]any `json:"timezone"`
	Cells    []heatmapCell  `json:"cells"`
	Max      heatmapMax     `json:"max"`
}

type heatmapCell struct {
	DOW  int    `json:"dow"`
	Hour int    `json:"hour"`
	Day  string `json:"day,omitempty"`
	metricSummary
}

type heatmapMax struct {
	Requests     int64   `json:"requests"`
	Failed       int64   `json:"failed"`
	TotalTokens  int64   `json:"total_tokens"`
	AvgLatencyMS float64 `json:"avg_latency_ms"`
}
