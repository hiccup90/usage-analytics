package main

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Dashboard 一次刷新会并发打多个聚合接口（overview / trends / dimensions /
// providers / credentials / heatmap），它们的过滤条件完全一致，之前每个接口都要
// 复制一份完整事件切片再全表过滤一遍。这里用「数据版本 + 短 TTL」缓存过滤结果，
// 让同一次刷新的扇出共享一次过滤。
//
// 返回的切片按只读约定使用：调用方不得原地排序或修改元素。
const (
	filteredCacheTTL        = 5 * time.Second
	filteredCacheMaxEntries = 24
)

// analyticsDataGen 在事件集合发生变化（写入、载入、保留期裁剪、重建 store）时自增，
// 使缓存立即失效，不必等 TTL 到期。
var analyticsDataGen atomic.Uint64

func bumpAnalyticsDataGen() { analyticsDataGen.Add(1) }

type filteredCacheEntry struct {
	gen     uint64
	events  []usageEvent
	expires time.Time
}

var (
	filteredCacheMu sync.Mutex
	filteredCache   = map[string]*filteredCacheEntry{}
)

func cachedFilteredEvents(st *analyticsStore, f queryFilter) []usageEvent {
	key := filterCacheKey(f)
	gen := analyticsDataGen.Load()
	now := time.Now()

	filteredCacheMu.Lock()
	if entry, ok := filteredCache[key]; ok && entry.gen == gen && now.Before(entry.expires) {
		events := entry.events
		filteredCacheMu.Unlock()
		return events
	}
	filteredCacheMu.Unlock()

	events := st.filterEvents(f)

	filteredCacheMu.Lock()
	if len(filteredCache) >= filteredCacheMaxEntries {
		for k, entry := range filteredCache {
			if entry.gen != gen || !now.Before(entry.expires) {
				delete(filteredCache, k)
			}
		}
		if len(filteredCache) >= filteredCacheMaxEntries {
			filteredCache = make(map[string]*filteredCacheEntry, filteredCacheMaxEntries)
		}
	}
	filteredCache[key] = &filteredCacheEntry{gen: gen, events: events, expires: now.Add(filteredCacheTTL)}
	filteredCacheMu.Unlock()
	return events
}

func resetFilteredEventsCache() {
	filteredCacheMu.Lock()
	filteredCache = make(map[string]*filteredCacheEntry, filteredCacheMaxEntries)
	filteredCacheMu.Unlock()
	bumpAnalyticsDataGen()
}

func filterCacheKey(f queryFilter) string {
	var b strings.Builder
	b.Grow(192)
	b.WriteString(strconv.FormatInt(f.From.UnixNano(), 10))
	b.WriteByte('|')
	b.WriteString(strconv.FormatInt(f.To.UnixNano(), 10))
	for _, v := range []string{
		f.Search, f.Provider, f.Model, f.ExecutorType, f.Alias, f.APIKeyRef,
		f.AuthRef, f.AuthType, f.Source, f.ReasoningEffort, f.ServiceTier, f.Status,
	} {
		b.WriteByte('|')
		b.WriteString(v)
	}
	return b.String()
}
