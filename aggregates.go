package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

func filterEvents(events []usageEvent, f queryFilter) []usageEvent {
	out := make([]usageEvent, 0, len(events))
	for _, ev := range events {
		if !f.From.IsZero() && ev.RequestedAt.Before(f.From) {
			continue
		}
		if !f.To.IsZero() && ev.RequestedAt.After(f.To) {
			continue
		}
		if f.Provider != "" && ev.Provider != f.Provider {
			continue
		}
		if f.Model != "" && ev.Model != f.Model {
			continue
		}
		if f.ExecutorType != "" && ev.ExecutorType != f.ExecutorType {
			continue
		}
		if f.Alias != "" && ev.Alias != f.Alias {
			continue
		}
		if f.APIKeyRef != "" && ev.APIKeyRef != f.APIKeyRef {
			continue
		}
		if f.AuthRef != "" && ev.AuthRef != f.AuthRef && ev.AuthIndex != f.AuthRef {
			continue
		}
		if f.AuthType != "" && ev.AuthType != f.AuthType {
			continue
		}
		if f.Source != "" && ev.Source != f.Source {
			continue
		}
		if f.ReasoningEffort != "" && ev.ReasoningEffort != f.ReasoningEffort {
			continue
		}
		if f.ServiceTier != "" && ev.ServiceTier != f.ServiceTier {
			continue
		}
		if f.Status != "" && f.Status != "all" && ev.Status != f.Status {
			continue
		}
		if f.Search != "" && !eventMatchesSearch(ev, f.Search) {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func eventMatchesSearch(ev usageEvent, search string) bool {
	q := strings.ToLower(strings.TrimSpace(search))
	if q == "" {
		return true
	}
	blob := strings.ToLower(strings.Join([]string{
		ev.ID, ev.Provider, ev.ExecutorType, ev.Model, ev.Alias, ev.APIKeyRef, ev.AuthRef, ev.AuthIndex, ev.AuthType, ev.Source, ev.ReasoningEffort, ev.ServiceTier, ev.Status, strconv.Itoa(ev.StatusCode), ev.FailureClass, ev.FailurePreview,
	}, " "))
	return strings.Contains(blob, q)
}

func summarize(events []usageEvent) metricSummary {
	var s metricSummary
	for _, ev := range events {
		addEventSummary(&s, ev)
	}
	finalizeSummary(&s)
	return s
}

func addEventSummary(s *metricSummary, ev usageEvent) {
	s.Requests++
	if ev.Failed {
		s.Failed++
	} else {
		s.Success++
	}
	s.InputTokens += ev.InputTokens
	s.OutputTokens += ev.OutputTokens
	s.ReasoningTokens += ev.ReasoningTokens
	s.CachedTokens += ev.CachedTokens
	s.CacheReadTokens += ev.CacheReadTokens
	s.CacheCreationTokens += ev.CacheCreationTokens
	s.TotalTokens += ev.TotalTokens
	s.latencyTotal += ev.LatencyMS
	s.ttftTotal += ev.TTFTMS
}

func finalizeSummary(s *metricSummary) {
	if s.Requests > 0 {
		s.SuccessRate = float64(s.Success) / float64(s.Requests)
		s.FailureRate = float64(s.Failed) / float64(s.Requests)
		s.AvgLatencyMS = float64(s.latencyTotal) / float64(s.Requests)
		s.AvgTTFTMS = float64(s.ttftTotal) / float64(s.Requests)
	}
}

func buildTrends(events []usageEvent, bucket string) []trendPoint {
	if bucket != "day" {
		bucket = "hour"
	}
	points := map[time.Time]*trendPoint{}
	for _, ev := range events {
		ts := ev.RequestedAt.UTC()
		if bucket == "day" {
			ts = time.Date(ts.Year(), ts.Month(), ts.Day(), 0, 0, 0, 0, time.UTC)
		} else {
			ts = time.Date(ts.Year(), ts.Month(), ts.Day(), ts.Hour(), 0, 0, 0, time.UTC)
		}
		p := points[ts]
		if p == nil {
			p = &trendPoint{TS: ts}
			points[ts] = p
		}
		p.Requests++
		if ev.Failed {
			p.Failed++
		} else {
			p.Success++
		}
		p.InputTokens += ev.InputTokens
		p.OutputTokens += ev.OutputTokens
		p.ReasoningTokens += ev.ReasoningTokens
		p.CachedTokens += ev.CachedTokens
		p.CacheReadTokens += ev.CacheReadTokens
		p.CacheCreationTokens += ev.CacheCreationTokens
		p.TotalTokens += ev.TotalTokens
		p.latencyTotal += ev.LatencyMS
		p.ttftTotal += ev.TTFTMS
	}
	out := make([]trendPoint, 0, len(points))
	for _, p := range points {
		if p.Requests > 0 {
			p.AvgLatencyMS = float64(p.latencyTotal) / float64(p.Requests)
			p.AvgTTFTMS = float64(p.ttftTotal) / float64(p.Requests)
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out
}

func buildDimensions(events []usageEvent, dimension, sortBy string, limit int) []dimensionItem {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	items := map[string]*dimensionItem{}
	for _, ev := range events {
		key := dimensionKey(ev, dimension)
		if key == "" {
			key = "未标记"
		}
		it := items[key]
		if it == nil {
			it = &dimensionItem{Key: key, Label: key}
			items[key] = it
		}
		it.Requests++
		if ev.Failed {
			it.Failed++
		} else {
			it.Success++
		}
		it.TotalTokens += ev.TotalTokens
		it.latencyTotal += ev.LatencyMS
	}
	out := make([]dimensionItem, 0, len(items))
	for _, it := range items {
		if it.Requests > 0 {
			it.FailureRate = float64(it.Failed) / float64(it.Requests)
			it.AvgLatencyMS = float64(it.latencyTotal) / float64(it.Requests)
		}
		out = append(out, *it)
	}
	sortDimensionItems(out, sortBy)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func sortDimensionItems(out []dimensionItem, sortBy string) {
	sort.Slice(out, func(i, j int) bool {
		switch sortBy {
		case "tokens", "total_tokens":
			if out[i].TotalTokens != out[j].TotalTokens {
				return out[i].TotalTokens > out[j].TotalTokens
			}
		case "failures", "failed":
			if out[i].Failed != out[j].Failed {
				return out[i].Failed > out[j].Failed
			}
		case "failure_rate":
			if out[i].FailureRate != out[j].FailureRate {
				return out[i].FailureRate > out[j].FailureRate
			}
		case "latency":
			if out[i].AvgLatencyMS != out[j].AvgLatencyMS {
				return out[i].AvgLatencyMS > out[j].AvgLatencyMS
			}
		default:
			if out[i].Requests != out[j].Requests {
				return out[i].Requests > out[j].Requests
			}
		}
		return out[i].Key < out[j].Key
	})
}

func dimensionKey(ev usageEvent, dimension string) string {
	switch dimension {
	case "provider":
		return ev.Provider
	case "model":
		return ev.Model
	case "executor_type":
		return ev.ExecutorType
	case "alias":
		return ev.Alias
	case "api_key", "key":
		return ev.APIKeyRef
	case "auth", "credential":
		return firstNonEmpty(ev.AuthIndex, ev.AuthRef)
	case "auth_type":
		return ev.AuthType
	case "source":
		return ev.Source
	case "reasoning_effort":
		return ev.ReasoningEffort
	case "service_tier":
		return ev.ServiceTier
	case "status":
		if ev.Failed && ev.StatusCode > 0 {
			return "failed:" + strconv.Itoa(ev.StatusCode)
		}
		return ev.Status
	case "failure_class":
		return ev.FailureClass
	default:
		return ev.Model
	}
}

func filterOptions(events []usageEvent) map[string]any {
	providers := uniqueStrings(events, func(ev usageEvent) string { return ev.Provider })
	models := uniqueStrings(events, func(ev usageEvent) string { return ev.Model })
	executorTypes := uniqueStrings(events, func(ev usageEvent) string { return ev.ExecutorType })
	aliases := uniqueStrings(events, func(ev usageEvent) string { return ev.Alias })
	keys := uniqueStrings(events, func(ev usageEvent) string { return ev.APIKeyRef })
	auths := uniqueStrings(events, func(ev usageEvent) string { return firstNonEmpty(ev.AuthIndex, ev.AuthRef) })
	authTypes := uniqueStrings(events, func(ev usageEvent) string { return ev.AuthType })
	sources := uniqueStrings(events, func(ev usageEvent) string { return ev.Source })
	reasoningEfforts := uniqueStrings(events, func(ev usageEvent) string { return ev.ReasoningEffort })
	serviceTiers := uniqueStrings(events, func(ev usageEvent) string { return ev.ServiceTier })
	return map[string]any{
		"providers":         providers,
		"models":            models,
		"executor_types":    executorTypes,
		"aliases":           aliases,
		"api_keys":          keys,
		"auths":             auths,
		"auth_types":        authTypes,
		"sources":           sources,
		"reasoning_efforts": reasoningEfforts,
		"service_tiers":     serviceTiers,
		"statuses":          []string{"success", "failed"},
	}
}

func uniqueStrings(events []usageEvent, fn func(usageEvent) string) []string {
	seen := map[string]bool{}
	for _, ev := range events {
		v := strings.TrimSpace(fn(ev))
		if v != "" {
			seen[v] = true
		}
	}
	out := make([]string, 0, len(seen))
	for v := range seen {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func recentFiltered(events []usageEvent, f queryFilter, limit int) []usageEvent {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	filtered := filterEvents(events, f)
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].RequestedAt.After(filtered[j].RequestedAt) })
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	return filtered
}

func buildProviderOverview(events []usageEvent, sortBy string, limit int) []providerOverviewItem {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	groups := map[string][]usageEvent{}
	for _, ev := range events {
		key := firstNonEmpty(ev.Provider, "未标记")
		groups[key] = append(groups[key], ev)
	}
	out := make([]providerOverviewItem, 0, len(groups))
	for provider, items := range groups {
		it := providerOverviewItem{
			Provider: provider,
			Label:    provider,
			Models:   buildDimensions(items, "model", "requests", 5),
			Keys:     buildDimensions(items, "api_key", "requests", 5),
			Auths:    buildDimensions(items, "auth", "requests", 5),
		}
		it.metricSummary = summarize(items)
		for i, ev := range items {
			if i == 0 || ev.RequestedAt.Before(it.FirstSeen) {
				it.FirstSeen = ev.RequestedAt
			}
			if i == 0 || ev.RequestedAt.After(it.LastSeen) {
				it.LastSeen = ev.RequestedAt
			}
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		switch sortBy {
		case "tokens", "total_tokens":
			if out[i].TotalTokens != out[j].TotalTokens {
				return out[i].TotalTokens > out[j].TotalTokens
			}
		case "failures", "failed":
			if out[i].Failed != out[j].Failed {
				return out[i].Failed > out[j].Failed
			}
		case "failure_rate":
			if out[i].FailureRate != out[j].FailureRate {
				return out[i].FailureRate > out[j].FailureRate
			}
		case "latency":
			if out[i].AvgLatencyMS != out[j].AvgLatencyMS {
				return out[i].AvgLatencyMS > out[j].AvgLatencyMS
			}
		default:
			if out[i].Requests != out[j].Requests {
				return out[i].Requests > out[j].Requests
			}
		}
		return out[i].Provider < out[j].Provider
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func buildCredentialSummaries(events []usageEvent, kind, sortBy string, limit int) []credentialSummaryItem {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "all"
	}
	groups := map[string][]usageEvent{}
	items := map[string]*credentialSummaryItem{}
	add := func(ev usageEvent, want string) {
		id, label, ok := credentialKey(ev, want)
		if !ok {
			return
		}
		it := items[id]
		if it == nil {
			it = &credentialSummaryItem{ID: id, Kind: want, Ref: strings.TrimPrefix(id, want+":"), Label: label}
			if want == "api_key" {
				it.APIKeyRef = ev.APIKeyRef
			} else {
				it.AuthRef = ev.AuthRef
				it.AuthIndex = ev.AuthIndex
				it.AuthType = ev.AuthType
			}
			items[id] = it
		}
		if it.Provider == "" {
			it.Provider = ev.Provider
		}
		if it.Source == "" {
			it.Source = ev.Source
		}
		if it.AuthType == "" {
			it.AuthType = ev.AuthType
		}
		groups[id] = append(groups[id], ev)
	}
	for _, ev := range events {
		switch kind {
		case "api_key":
			add(ev, "api_key")
		case "auth":
			add(ev, "auth")
		default:
			add(ev, "api_key")
			add(ev, "auth")
		}
	}
	out := make([]credentialSummaryItem, 0, len(items))
	for id, item := range items {
		eventsForItem := groups[id]
		item.metricSummary = summarize(eventsForItem)
		for i, ev := range eventsForItem {
			if i == 0 || ev.RequestedAt.Before(item.FirstSeen) {
				item.FirstSeen = ev.RequestedAt
			}
			if i == 0 || ev.RequestedAt.After(item.LastSeen) {
				item.LastSeen = ev.RequestedAt
				item.LastStatus = ev.Status
				item.LastStatusCode = ev.StatusCode
			}
		}
		item.Models = buildDimensions(eventsForItem, "model", "requests", 5)
		item.FailureClasses = buildFailureClassSummary(failedEvents(eventsForItem), 5, 0)
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool {
		switch sortBy {
		case "tokens", "total_tokens":
			if out[i].TotalTokens != out[j].TotalTokens {
				return out[i].TotalTokens > out[j].TotalTokens
			}
		case "failures", "failed":
			if out[i].Failed != out[j].Failed {
				return out[i].Failed > out[j].Failed
			}
		case "failure_rate":
			if out[i].FailureRate != out[j].FailureRate {
				return out[i].FailureRate > out[j].FailureRate
			}
		case "latency":
			if out[i].AvgLatencyMS != out[j].AvgLatencyMS {
				return out[i].AvgLatencyMS > out[j].AvgLatencyMS
			}
		case "last_seen":
			if !out[i].LastSeen.Equal(out[j].LastSeen) {
				return out[i].LastSeen.After(out[j].LastSeen)
			}
		default:
			if out[i].Requests != out[j].Requests {
				return out[i].Requests > out[j].Requests
			}
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func credentialKey(ev usageEvent, kind string) (string, string, bool) {
	switch kind {
	case "api_key":
		if ev.APIKeyRef == "" {
			return "", "", false
		}
		return "api_key:" + ev.APIKeyRef, ev.APIKeyRef, true
	case "auth":
		ref := firstNonEmpty(ev.AuthIndex, ev.AuthRef)
		if ref == "" {
			return "", "", false
		}
		label := ev.AuthRef
		if ev.AuthIndex != "" {
			label = "auth #" + ev.AuthIndex
		}
		if label == "" {
			label = ref
		}
		return "auth:" + ref, label, true
	default:
		return "", "", false
	}
}

func failedEvents(events []usageEvent) []usageEvent {
	out := make([]usageEvent, 0)
	for _, ev := range events {
		if ev.Failed {
			out = append(out, ev)
		}
	}
	return out
}

func buildFailureInsights(events []usageEvent, limit int, recentLimit int) failureInsights {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if recentLimit <= 0 || recentLimit > 100 {
		recentLimit = 20
	}
	failed := failedEvents(events)
	sort.Slice(failed, func(i, j int) bool { return failed[i].RequestedAt.After(failed[j].RequestedAt) })
	recent := failed
	if len(recent) > recentLimit {
		recent = recent[:recentLimit]
	}
	return failureInsights{
		Summary:        summarize(events),
		FailedSummary:  summarize(failed),
		ByStatusCode:   buildStatusCodeSummary(failed, limit),
		ByFailureClass: buildFailureClassSummary(failed, limit, 2),
		ByProvider:     buildDimensions(failed, "provider", "failed", limit),
		ByModel:        buildDimensions(failed, "model", "failed", limit),
		Recent:         recent,
	}
}

func buildStatusCodeSummary(events []usageEvent, limit int) []statusCodeSummary {
	items := map[int]*statusCodeSummary{}
	for _, ev := range events {
		code := ev.StatusCode
		it := items[code]
		if it == nil {
			it = &statusCodeSummary{StatusCode: code}
			items[code] = it
		}
		it.Failed++
		if ev.RequestedAt.After(it.LastSeen) {
			it.LastSeen = ev.RequestedAt
		}
	}
	out := make([]statusCodeSummary, 0, len(items))
	for _, it := range items {
		if len(events) > 0 {
			it.RateOfFailures = float64(it.Failed) / float64(len(events))
		}
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Failed != out[j].Failed {
			return out[i].Failed > out[j].Failed
		}
		return out[i].StatusCode < out[j].StatusCode
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func buildFailureClassSummary(events []usageEvent, limit int, exampleLimit int) []failureClassSummary {
	items := map[string]*failureClassSummary{}
	for _, ev := range events {
		klass := firstNonEmpty(ev.FailureClass, "unknown")
		it := items[klass]
		if it == nil {
			it = &failureClassSummary{FailureClass: klass}
			items[klass] = it
		}
		it.Failed++
		if ev.RequestedAt.After(it.LastSeen) {
			it.LastSeen = ev.RequestedAt
		}
		if exampleLimit > 0 && len(it.Examples) < exampleLimit {
			it.Examples = append(it.Examples, failureSampleFromEvent(ev))
		}
	}
	out := make([]failureClassSummary, 0, len(items))
	for _, it := range items {
		if len(events) > 0 {
			it.RateOfFailures = float64(it.Failed) / float64(len(events))
		}
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Failed != out[j].Failed {
			return out[i].Failed > out[j].Failed
		}
		return out[i].FailureClass < out[j].FailureClass
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func failureSampleFromEvent(ev usageEvent) failureSample {
	return failureSample{
		RequestedAt:    ev.RequestedAt,
		Provider:       ev.Provider,
		Model:          firstNonEmpty(ev.Model, ev.Alias),
		APIKeyRef:      ev.APIKeyRef,
		AuthRef:        ev.AuthRef,
		AuthIndex:      ev.AuthIndex,
		AuthType:       ev.AuthType,
		StatusCode:     ev.StatusCode,
		FailureClass:   ev.FailureClass,
		FailurePreview: ev.FailurePreview,
		LatencyMS:      ev.LatencyMS,
		TTFTMS:         ev.TTFTMS,
	}
}

func buildAlerts(events []usageEvent, opts alertOptions) []alertItem {
	if opts.MinRequests <= 0 {
		opts.MinRequests = 5
	}
	if opts.FailureRateWarn <= 0 {
		opts.FailureRateWarn = 0.2
	}
	if opts.FailureRateCritical <= 0 {
		opts.FailureRateCritical = 0.5
	}
	if opts.LatencyWarnMS <= 0 {
		opts.LatencyWarnMS = 5000
	}
	alerts := make([]alertItem, 0)
	for _, dimension := range []string{"provider", "model", "api_key", "auth"} {
		groups := groupEventsByDimension(events, dimension)
		for key, group := range groups {
			if key == "" || int64(len(group)) < opts.MinRequests {
				continue
			}
			s := summarize(group)
			last := lastSeen(group)
			if s.Requests >= opts.MinRequests && s.Success == 0 {
				alerts = append(alerts, alertItem{ID: "zero-success:" + dimension + ":" + key, Severity: "critical", Type: "zero_success", Dimension: dimension, Key: key, Title: alertTitle(dimension, "全部失败"), Message: fmt.Sprintf("%s 在当前范围内 %d 次请求均未成功；第一版仅提示，不自动处置。", alertLabel(dimension, key), s.Requests), Requests: s.Requests, Failed: s.Failed, FailureRate: s.FailureRate, AvgLatencyMS: s.AvgLatencyMS, LastSeen: last})
				continue
			}
			if s.Requests >= opts.MinRequests && s.FailureRate >= opts.FailureRateWarn {
				sev := severityForFailureRate(s.FailureRate, opts)
				alerts = append(alerts, alertItem{ID: "high-failure-rate:" + dimension + ":" + key, Severity: sev, Type: "high_failure_rate", Dimension: dimension, Key: key, Title: alertTitle(dimension, "失败率偏高"), Message: fmt.Sprintf("%s 在当前范围内失败率为 %.1f%%；第一版仅提示，不自动处置。", alertLabel(dimension, key), s.FailureRate*100), Requests: s.Requests, Failed: s.Failed, FailureRate: s.FailureRate, AvgLatencyMS: s.AvgLatencyMS, LastSeen: last})
			}
			if s.Requests >= opts.MinRequests && s.AvgLatencyMS >= opts.LatencyWarnMS {
				alerts = append(alerts, alertItem{ID: "high-latency:" + dimension + ":" + key, Severity: "warning", Type: "high_latency", Dimension: dimension, Key: key, Title: alertTitle(dimension, "平均延迟偏高"), Message: fmt.Sprintf("%s 当前平均延迟约 %.0fms。", alertLabel(dimension, key), s.AvgLatencyMS), Requests: s.Requests, Failed: s.Failed, FailureRate: s.FailureRate, AvgLatencyMS: s.AvgLatencyMS, LastSeen: last})
			}
			statusCounts := map[int]int64{}
			statusLast := map[int]time.Time{}
			for _, ev := range group {
				if !ev.Failed || ev.StatusCode == 0 || !interestingStatusCode(ev.StatusCode) {
					continue
				}
				statusCounts[ev.StatusCode]++
				if ev.RequestedAt.After(statusLast[ev.StatusCode]) {
					statusLast[ev.StatusCode] = ev.RequestedAt
				}
			}
			for code, count := range statusCounts {
				if count < opts.MinRequests {
					continue
				}
				alerts = append(alerts, alertItem{ID: fmt.Sprintf("repeated-status:%s:%s:%d", dimension, key, code), Severity: severityForStatusCode(code), Type: "repeated_status_code", Dimension: dimension, Key: key, Title: alertTitle(dimension, fmt.Sprintf("多次 %d", code)), Message: fmt.Sprintf("%s 当前范围内出现 %d 次 %d；第一版仅提示，不自动处置。", alertLabel(dimension, key), count, code), Requests: s.Requests, Failed: count, FailureRate: s.FailureRate, AvgLatencyMS: s.AvgLatencyMS, StatusCode: code, LastSeen: statusLast[code]})
			}
		}
	}
	sort.Slice(alerts, func(i, j int) bool {
		if alertSeverityRank(alerts[i].Severity) != alertSeverityRank(alerts[j].Severity) {
			return alertSeverityRank(alerts[i].Severity) > alertSeverityRank(alerts[j].Severity)
		}
		if !alerts[i].LastSeen.Equal(alerts[j].LastSeen) {
			return alerts[i].LastSeen.After(alerts[j].LastSeen)
		}
		return alerts[i].ID < alerts[j].ID
	})
	if len(alerts) > 50 {
		alerts = alerts[:50]
	}
	return alerts
}

func groupEventsByDimension(events []usageEvent, dimension string) map[string][]usageEvent {
	groups := map[string][]usageEvent{}
	for _, ev := range events {
		key := dimensionKey(ev, dimension)
		if key == "" {
			continue
		}
		groups[key] = append(groups[key], ev)
	}
	return groups
}

func lastSeen(events []usageEvent) time.Time {
	var out time.Time
	for _, ev := range events {
		if ev.RequestedAt.After(out) {
			out = ev.RequestedAt
		}
	}
	return out
}

func severityForFailureRate(rate float64, opts alertOptions) string {
	if rate >= opts.FailureRateCritical {
		return "critical"
	}
	return "warning"
}

func severityForStatusCode(code int) string {
	switch code {
	case 401, 403, 429:
		return "critical"
	default:
		return "warning"
	}
}

func alertSeverityRank(sev string) int {
	switch sev {
	case "critical":
		return 3
	case "warning":
		return 2
	default:
		return 1
	}
}

func interestingStatusCode(code int) bool {
	switch code {
	case 401, 403, 408, 429, 500, 502, 503, 504:
		return true
	default:
		return false
	}
}

func alertTitle(dimension, suffix string) string {
	switch dimension {
	case "provider":
		return "Provider " + suffix
	case "model":
		return "模型 " + suffix
	case "api_key":
		return "客户端 Key " + suffix
	case "auth":
		return "凭证 " + suffix
	default:
		return suffix
	}
}

func alertLabel(dimension, key string) string {
	if dimension == "auth" && !strings.HasPrefix(key, "auth") {
		return "auth #" + key
	}
	return key
}

func buildHeatmap(events []usageEvent, bucket string, offsetMinutes int) heatmapPayload {
	if bucket != "hour_of_day" && bucket != "day" {
		bucket = "hour_of_week"
	}
	cells := map[string]*heatmapCell{}
	offset := time.Duration(offsetMinutes) * time.Minute
	for _, ev := range events {
		ts := ev.RequestedAt.UTC().Add(offset)
		cell := heatmapCell{DOW: int(ts.Weekday()), Hour: ts.Hour()}
		key := ""
		switch bucket {
		case "day":
			day := ts.Format("2006-01-02")
			cell.Day = day
			cell.Hour = 0
			cell.DOW = int(ts.Weekday())
			key = day
		case "hour_of_day":
			cell.DOW = 0
			key = strconv.Itoa(cell.Hour)
		default:
			key = fmt.Sprintf("%d:%d", cell.DOW, cell.Hour)
		}
		it := cells[key]
		if it == nil {
			it = &cell
			cells[key] = it
		}
		addEventSummary(&it.metricSummary, ev)
	}
	out := make([]heatmapCell, 0, len(cells))
	var max heatmapMax
	for _, it := range cells {
		finalizeSummary(&it.metricSummary)
		if it.Requests > max.Requests {
			max.Requests = it.Requests
		}
		if it.Failed > max.Failed {
			max.Failed = it.Failed
		}
		if it.TotalTokens > max.TotalTokens {
			max.TotalTokens = it.TotalTokens
		}
		if it.AvgLatencyMS > max.AvgLatencyMS {
			max.AvgLatencyMS = it.AvgLatencyMS
		}
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Day != out[j].Day {
			return out[i].Day < out[j].Day
		}
		if out[i].DOW != out[j].DOW {
			return out[i].DOW < out[j].DOW
		}
		return out[i].Hour < out[j].Hour
	})
	return heatmapPayload{Bucket: bucket, Timezone: map[string]any{"offset_min": offsetMinutes, "note": "Bucket timestamps are calculated by applying offset_min to requested_at."}, Cells: out, Max: max}
}
