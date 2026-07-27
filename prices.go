package main

type priceEntry struct {
	Provider                string  `json:"provider"`
	ModelPattern            string  `json:"model_pattern"`
	InputPerMillion         float64 `json:"input_per_million"`
	OutputPerMillion        float64 `json:"output_per_million"`
	ReasoningPerMillion     float64 `json:"reasoning_per_million"`
	CacheReadPerMillion     float64 `json:"cache_read_per_million"`
	CacheCreationPerMillion float64 `json:"cache_creation_per_million"`
	Currency                string  `json:"currency"`
}

func costEstimateAvailable() bool { return false }
