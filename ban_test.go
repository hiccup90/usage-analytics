package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"usage-analytics/cpasdk/pluginapi"
)

// fakeCPA captures PATCH bodies sent to /v0/management/auth-files/status so
// tests can assert the exact disable/enable payload (grok-style: {"name","disabled"}).
type fakeCPA struct {
	mu      sync.Mutex
	patches []map[string]any
	// missing marks auth ids that should return 404 (auth file not found).
	missing map[string]bool
	// failNext, when >0, makes the next N calls return a transport-style 500.
	failNext int
}

func (f *fakeCPA) do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var payload map[string]any
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(raw, &payload)
	}
	if f.failNext > 0 {
		f.failNext--
		return jsonHTTPResponse(http.StatusInternalServerError, `{"error":"boom"}`), nil
	}
	name, _ := payload["name"].(string)
	if f.missing[name] {
		return jsonHTTPResponse(http.StatusNotFound, `{"error":"auth file not found"}`), nil
	}
	f.patches = append(f.patches, payload)
	return jsonHTTPResponse(http.StatusOK, `{"ok":true}`), nil
}

func (f *fakeCPA) lastPatch() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.patches) == 0 {
		return nil
	}
	return f.patches[len(f.patches)-1]
}

func (f *fakeCPA) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.patches)
}

func jsonHTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
}

// resetBanSubsystem tears down any running ban workers/restore loop from a prior
// test and reinitializes the package globals fresh.
func resetBanSubsystem() {
	stopBanRestoreLoop()
	stopBanDisposeWorkers()
	stopBanPersistWorker()
	globalBanDispose = newBanDisposeQueue(banDisposeQueueCapacity, 2)
	globalBanPersist = newBanPersistWorker()
	restoreOnce = sync.Once{}
	restoreStop = nil
	restoreDone = nil
	activeStore.Clear()
}

// installFakeCPA wires the fake CPA endpoint and a management password, resets
// the ban subsystem, and stops workers on cleanup (before TempDir removal so a
// late persist write cannot leave bans.json behind). It returns the fake.
func installFakeCPA(t *testing.T) *fakeCPA {
	t.Helper()
	resetBanSubsystem()
	f := &fakeCPA{missing: map[string]bool{}}
	setCPAManagementDial("http://127.0.0.1:8317", f.do)
	t.Setenv("MANAGEMENT_PASSWORD", "test-secret")
	t.Cleanup(func() {
		stopBanRestoreLoop()
		stopBanDisposeWorkers()
		stopBanPersistWorker()
	})
	return f
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}

func failedRecord(provider, authID string, status int, body string, headers http.Header) pluginapi.UsageRecord {
	return pluginapi.UsageRecord{
		Provider:        provider,
		AuthID:          authID,
		Failed:          true,
		Failure:         pluginapi.UsageFailure{StatusCode: status, Body: body},
		ResponseHeaders: headers,
	}
}

func TestDetectBanClassifiesByStatus(t *testing.T) {
	cfg := defaultPluginConfig()
	cfg.AutobanEnabled = true
	now := time.Unix(1_700_000_000, 0).UTC()

	cases := []struct {
		name        string
		status      int
		body        string
		headers     http.Header
		wantCat     string
		wantSource  string
		wantPerm    bool // permanent (manual_unban)
		wantNoMatch bool
	}{
		{name: "429 quota timed", status: http.StatusTooManyRequests, wantCat: banCategoryQuota, wantPerm: false},
		{name: "401 unauthorized permanent", status: http.StatusUnauthorized, wantCat: banCategoryUnauthorized, wantSource: resetSourceManual, wantPerm: true},
		{name: "402 spending permanent", status: http.StatusPaymentRequired, wantCat: banCategorySpendingLimit, wantSource: resetSourceManual, wantPerm: true},
		{name: "403 permission permanent", status: http.StatusForbidden, body: `{"error":"access denied"}`, wantCat: banCategoryPermission, wantSource: resetSourceManual, wantPerm: true},
		{name: "403 content safety exempt", status: http.StatusForbidden, body: `{"error":{"message":"content violates usage guidelines"}}`, wantNoMatch: true},
		{name: "500 ignored", status: http.StatusInternalServerError, wantNoMatch: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := failedRecord("openai", "auth-x", tc.status, tc.body, tc.headers)
			entry, ok := detectBan(rec, cfg, now)
			if tc.wantNoMatch {
				if ok {
					t.Fatalf("expected no ban, got %#v", entry)
				}
				return
			}
			if !ok {
				t.Fatal("expected ban match")
			}
			if entry.Category != tc.wantCat {
				t.Fatalf("category=%q want %q", entry.Category, tc.wantCat)
			}
			if tc.wantSource != "" && entry.ResetSource != tc.wantSource {
				t.Fatalf("reset_source=%q want %q", entry.ResetSource, tc.wantSource)
			}
			isPermanent := entry.ResetAt.After(now.AddDate(50, 0, 0))
			if isPermanent != tc.wantPerm {
				t.Fatalf("permanent=%v want %v (reset_at=%s)", isPermanent, tc.wantPerm, entry.ResetAt)
			}
			if entry.StatusCode != tc.status {
				t.Fatalf("status_code=%d want %d", entry.StatusCode, tc.status)
			}
		})
	}
}

func TestDetect429UsesRetryAfter(t *testing.T) {
	cfg := defaultPluginConfig()
	cfg.AutobanEnabled = true
	now := time.Unix(1_700_000_000, 0).UTC()
	rec := failedRecord("gemini", "auth-r", http.StatusTooManyRequests, "", http.Header{"Retry-After": []string{"120"}})
	entry, ok := detectBan(rec, cfg, now)
	if !ok {
		t.Fatal("expected ban")
	}
	if got := entry.ResetAt.Sub(now); got != 120*time.Second {
		t.Fatalf("reset window=%s want 120s", got)
	}
	if entry.ResetSource != "header_relative" {
		t.Fatalf("reset_source=%q want header_relative", entry.ResetSource)
	}
}

func TestDetect429UsesRateLimitDurationHeader(t *testing.T) {
	cfg := defaultPluginConfig()
	cfg.AutobanEnabled = true
	now := time.Unix(1_700_000_000, 0).UTC()
	rec := failedRecord("openai", "auth-r", http.StatusTooManyRequests, "", http.Header{"x-ratelimit-reset-requests": []string{"1m30s"}})
	entry, ok := detectBan(rec, cfg, now)
	if !ok {
		t.Fatal("expected ban")
	}
	if got := entry.ResetAt.Sub(now); got != 90*time.Second {
		t.Fatalf("reset window=%s want 90s", got)
	}
	if entry.ResetSource != "header_relative" {
		t.Fatalf("reset_source=%q want header_relative", entry.ResetSource)
	}
}

func TestDetect429IgnoresStaleDateForFallback(t *testing.T) {
	cfg := defaultPluginConfig()
	cfg.AutobanEnabled = true
	now := time.Unix(1_700_000_000, 0).UTC()
	fallback := 24 * time.Hour
	rec := failedRecord("openai", "auth-r", http.StatusTooManyRequests, "", http.Header{"Date": []string{now.Add(-time.Hour).Format(http.TimeFormat)}})
	entry, ok := detectBan(rec, cfg, now)
	if !ok {
		t.Fatal("expected ban")
	}
	if got := entry.ResetAt.Sub(now); got != fallback {
		t.Fatalf("reset window=%s want %s", got, fallback)
	}
	if entry.ResetSource != "local_plus_fallback" {
		t.Fatalf("reset_source=%q want local_plus_fallback", entry.ResetSource)
	}
}

func TestDetect429AcceptsZeroRetryAfter(t *testing.T) {
	cfg := defaultPluginConfig()
	cfg.AutobanEnabled = true
	now := time.Unix(1_700_000_000, 0).UTC()
	rec := failedRecord("openai", "auth-r", http.StatusTooManyRequests, "", http.Header{"Retry-After": []string{"0"}})
	entry, ok := detectBan(rec, cfg, now)
	if !ok {
		t.Fatal("expected ban")
	}
	if !entry.ResetAt.Equal(now) || entry.ResetSource != "header_relative" {
		t.Fatalf("reset_at=%s reset_source=%q want now/header_relative", entry.ResetAt, entry.ResetSource)
	}
}

func TestBanStoreUsesLatestQuotaWindow(t *testing.T) {
	store := newBanStore()
	now := time.Unix(1_700_000_000, 0).UTC()
	store.Set(banEntry{AuthID: "auth-r", Category: banCategoryQuota, ResetAt: now.Add(24 * time.Hour), ResetSource: "local_plus_fallback"})
	store.Set(banEntry{AuthID: "auth-r", Category: banCategoryQuota, ResetAt: now.Add(90 * time.Second), ResetSource: "header_relative"})
	entry, ok := store.Get("auth-r")
	if !ok {
		t.Fatal("expected quota ban")
	}
	if got := entry.ResetAt.Sub(now); got != 90*time.Second {
		t.Fatalf("reset window=%s want 90s", got)
	}
}

func TestMaybeAutobanDisablesInCPAWithDirectAuthID(t *testing.T) {
	resetTestState(t)
	f := installFakeCPA(t)
	cfg := loadedConfig()
	cfg.AutobanEnabled = true
	currentConfig.Store(cfg)
	startBanDisposeWorkers()
	t.Cleanup(stopBanDisposeWorkers)

	now := time.Now().UTC()
	maybeAutoban(failedRecord("anthropic", "auth-123", http.StatusUnauthorized, "", nil), cfg, now)

	// Local ban is recorded immediately.
	entry, ok := activeStore.Get("auth-123")
	if !ok {
		t.Fatal("local ban not recorded")
	}
	if entry.Category != banCategoryUnauthorized {
		t.Fatalf("category=%q", entry.Category)
	}

	// Background dispose eventually PATCHes CPA.
	waitFor(t, func() bool { return f.count() >= 1 })
	patch := f.lastPatch()
	if patch["name"] != "auth-123" {
		t.Fatalf("PATCH name=%v want auth-123 (must be raw authID, no transform)", patch["name"])
	}
	if patch["disabled"] != true {
		t.Fatalf("PATCH disabled=%v want true", patch["disabled"])
	}
	waitFor(t, func() bool {
		e, ok := activeStore.Get("auth-123")
		return ok && e.CpaSynced
	})
}

func TestUnbanReenablesAndDropsBan(t *testing.T) {
	resetTestState(t)
	f := installFakeCPA(t)

	now := time.Now().UTC()
	entry := banEntry{
		AuthID:      "auth-unban",
		Provider:    "openai",
		Category:    banCategoryUnauthorized,
		StatusCode:  http.StatusUnauthorized,
		ResetAt:     permanentResetAt(now),
		ResetSource: resetSourceManual,
		CpaSynced:   true,
	}
	activeStore.Set(entry)

	enabled, removed, err := unbanOneAccount("auth-unban", "test-secret", nil)
	if err != nil {
		t.Fatalf("unban: %v", err)
	}
	if !enabled || !removed {
		t.Fatalf("enabled=%v removed=%v want both true", enabled, removed)
	}
	if _, ok := activeStore.Get("auth-unban"); ok {
		t.Fatal("ban should be removed after unban")
	}
	patch := f.lastPatch()
	if patch["name"] != "auth-unban" || patch["disabled"] != false {
		t.Fatalf("unban PATCH=%v want {name:auth-unban,disabled:false}", patch)
	}
}

func TestRestoreExpiredQuotaBanReenables(t *testing.T) {
	resetTestState(t)
	f := installFakeCPA(t)

	now := time.Now().UTC()
	// Expired quota ban, already synced to CPA (disabled).
	activeStore.Set(banEntry{
		AuthID:      "auth-expired",
		Provider:    "openai",
		Category:    banCategoryQuota,
		StatusCode:  http.StatusTooManyRequests,
		BannedAt:    now.Add(-2 * time.Hour),
		ResetAt:     now.Add(-time.Minute),
		ResetSource: "local_plus_fallback",
		CpaSynced:   true,
	})

	restored, failed := restoreExpiredBans(activeStore, now)
	if restored != 1 || failed != 0 {
		t.Fatalf("restored=%d failed=%d want 1/0", restored, failed)
	}
	if _, ok := activeStore.Get("auth-expired"); ok {
		t.Fatal("expired quota ban should be removed after restore")
	}
	patch := f.lastPatch()
	if patch["disabled"] != false {
		t.Fatalf("restore should re-enable (disabled=false), got %v", patch)
	}
}

func TestRestoreKeepsManualBan(t *testing.T) {
	resetTestState(t)
	installFakeCPA(t)

	now := time.Now().UTC()
	// Manual/permanent ban whose reset_at is far in the future: never restored.
	activeStore.Set(banEntry{
		AuthID:      "auth-manual",
		Provider:    "openai",
		Category:    banCategoryUnauthorized,
		StatusCode:  http.StatusUnauthorized,
		BannedAt:    now,
		ResetAt:     permanentResetAt(now),
		ResetSource: resetSourceManual,
		CpaSynced:   true,
	})

	restored, _ := restoreExpiredBans(activeStore, now)
	if restored != 0 {
		t.Fatalf("restored=%d want 0 (manual ban must persist)", restored)
	}
	if _, ok := activeStore.Get("auth-manual"); !ok {
		t.Fatal("manual ban must not be removed")
	}
}

func TestBanStatusCountsByCategory(t *testing.T) {
	resetTestState(t)
	now := time.Now().UTC()
	activeStore.Clear()
	activeStore.Set(banEntry{AuthID: "a1", Category: banCategoryQuota, StatusCode: 429, ResetAt: now.Add(time.Hour)})
	activeStore.Set(banEntry{AuthID: "a2", Category: banCategoryUnauthorized, StatusCode: 401, ResetAt: permanentResetAt(now), ResetSource: resetSourceManual})
	activeStore.Set(banEntry{AuthID: "a3", Category: banCategoryPermission, StatusCode: 403, ResetAt: permanentResetAt(now), ResetSource: resetSourceManual})

	status := banStatus()
	if status["count"].(int) != 3 {
		t.Fatalf("count=%v want 3", status["count"])
	}
	if status["quota_count"].(int) != 1 {
		t.Fatalf("quota_count=%v want 1", status["quota_count"])
	}
	if status["unauthorized_count"].(int) != 1 {
		t.Fatalf("unauthorized_count=%v want 1", status["unauthorized_count"])
	}
	if status["permission_count"].(int) != 1 {
		t.Fatalf("permission_count=%v want 1", status["permission_count"])
	}
	bans, ok := status["bans"].([]map[string]any)
	if !ok || len(bans) != 3 {
		t.Fatalf("bans payload malformed: %#v", status["bans"])
	}
	// Ensure no raw secrets in output (auth ids are references only in this plugin).
	blob, _ := json.Marshal(status)
	for _, secret := range []string{"Bearer", "test-secret", "Authorization"} {
		if strings.Contains(string(blob), secret) {
			t.Fatalf("ban status leaked %q: %s", secret, blob)
		}
	}
}

func TestUsageHandleTriggersAutobanEndToEnd(t *testing.T) {
	resetTestState(t)
	f := installFakeCPA(t)
	cfg := defaultPluginConfig()
	cfg.AutobanEnabled = true
	cfg.FlushIntervalMS = 50
	currentConfig.Store(cfg)
	if err := startAnalyticsStore(cfg); err != nil {
		t.Fatalf("start store: %v", err)
	}
	t.Cleanup(shutdownAnalyticsStore)
	startBanDisposeWorkers()

	now := time.Now().UTC()
	rec := failedRecord("openai", "auth-e2e", http.StatusTooManyRequests, "", http.Header{"Retry-After": []string{"60"}})
	if !handleUsageRecord(rec, now) {
		t.Fatal("usage record not accepted")
	}
	// Analytics path still records the event; autoban path bans + disables.
	waitFor(t, func() bool {
		_, ok := activeStore.Get("auth-e2e")
		return ok
	})
	waitFor(t, func() bool { return f.count() >= 1 })
	if p := f.lastPatch(); p["name"] != "auth-e2e" || p["disabled"] != true {
		t.Fatalf("autoban PATCH=%v", p)
	}
}

// TestAuthOpLocksReleasedAfterUse pins the refcount reclaim: the lock table must
// shrink back after operations finish, otherwise it grows with every auth id ever
// seen on the usage path.
func TestAuthOpLocksReleasedAfterUse(t *testing.T) {
	before := authOpLockCount()
	for i := 0; i < 200; i++ {
		id := "auth-churn-" + strconv.Itoa(i)
		if err := withAuthOp(id, func() error { return nil }); err != nil {
			t.Fatalf("withAuthOp: %v", err)
		}
	}
	if got := authOpLockCount(); got != before {
		t.Fatalf("authOpLocks leaked: before=%d after=%d", before, got)
	}
}

// TestAuthOpLocksStillSerializeSameAuth guards that adding reclaim did not break
// mutual exclusion for concurrent ops on one auth id.
func TestAuthOpLocksStillSerializeSameAuth(t *testing.T) {
	var concurrent, maxConcurrent atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = withAuthOp("auth-serial", func() error {
				n := concurrent.Add(1)
				for {
					old := maxConcurrent.Load()
					if n <= old || maxConcurrent.CompareAndSwap(old, n) {
						break
					}
				}
				time.Sleep(time.Millisecond)
				concurrent.Add(-1)
				return nil
			})
		}()
	}
	wg.Wait()
	if got := maxConcurrent.Load(); got != 1 {
		t.Fatalf("max concurrent holders=%d want 1", got)
	}
	if got := authOpLockCount(); got != 0 {
		t.Fatalf("authOpLocks not reclaimed: %d", got)
	}
}

// TestUnbanRejectsRawAuthID pins the tightened contract: only the redacted ban_id
// is accepted, so the route cannot be pointed at an arbitrary CPA auth file.
func TestUnbanRejectsRawAuthID(t *testing.T) {
	resetTestState(t)
	f := installFakeCPA(t)
	now := time.Now().UTC()
	activeStore.Set(banEntry{
		AuthID:      "auth-raw-reject",
		Category:    banCategoryUnauthorized,
		StatusCode:  http.StatusUnauthorized,
		ResetAt:     permanentResetAt(now),
		ResetSource: resetSourceManual,
		CpaSynced:   true,
	})

	resp := dispatchManagement(pluginapi.ManagementRequest{
		Method:  http.MethodPost,
		Path:    "/v0/management/plugins/usage-analytics/bans/unban",
		Headers: http.Header{"X-Management-Key": []string{"test-secret"}},
		Body:    []byte(`{"auth_id":"auth-raw-reject"}`),
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s want 400", resp.StatusCode, resp.Body)
	}
	if f.count() != 0 {
		t.Fatalf("raw auth_id must not reach CPA, got %d PATCH calls", f.count())
	}
	if _, ok := activeStore.Get("auth-raw-reject"); !ok {
		t.Fatal("ban should remain after rejected unban")
	}
}

// TestUnbanByBanIDSucceedsWithoutLeakingAuthID checks the dashboard path end to
// end: ban_id in, CPA enable out, and no raw auth id in the response.
func TestUnbanByBanIDSucceedsWithoutLeakingAuthID(t *testing.T) {
	resetTestState(t)
	f := installFakeCPA(t)
	if _, err := ensureAnalyticsStore(); err != nil {
		t.Fatalf("ensure store: %v", err)
	}
	t.Cleanup(shutdownAnalyticsStore)

	now := time.Now().UTC()
	activeStore.Set(banEntry{
		AuthID:      "auth-by-ban-id",
		Category:    banCategoryUnauthorized,
		StatusCode:  http.StatusUnauthorized,
		ResetAt:     permanentResetAt(now),
		ResetSource: resetSourceManual,
		CpaSynced:   true,
	})
	banID := hmacRef("ban", "auth-by-ban-id", currentAnalyticsSalt())

	resp := dispatchManagement(pluginapi.ManagementRequest{
		Method:  http.MethodPost,
		Path:    "/v0/management/plugins/usage-analytics/bans/unban",
		Headers: http.Header{"X-Management-Key": []string{"test-secret"}},
		Body:    []byte(`{"ban_id":"` + banID + `"}`),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.StatusCode, resp.Body)
	}
	if strings.Contains(string(resp.Body), "auth-by-ban-id") {
		t.Fatalf("unban response leaked raw auth id: %s", resp.Body)
	}
	if _, ok := activeStore.Get("auth-by-ban-id"); ok {
		t.Fatal("ban should be removed")
	}
	if p := f.lastPatch(); p["name"] != "auth-by-ban-id" || p["disabled"] != false {
		t.Fatalf("enable PATCH=%v", p)
	}
}

// TestUnbanUnknownBanIDReturns404 keeps unknown refs from reaching CPA at all.
func TestUnbanUnknownBanIDReturns404(t *testing.T) {
	resetTestState(t)
	f := installFakeCPA(t)
	resp := dispatchManagement(pluginapi.ManagementRequest{
		Method:  http.MethodPost,
		Path:    "/v0/management/plugins/usage-analytics/bans/unban",
		Headers: http.Header{"X-Management-Key": []string{"test-secret"}},
		Body:    []byte(`{"ban_id":"ban:doesnotexist"}`),
	})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status=%d body=%s want 404", resp.StatusCode, resp.Body)
	}
	if f.count() != 0 {
		t.Fatalf("unknown ban_id must not reach CPA, got %d calls", f.count())
	}
}

// TestBanSummaryOmitsRowsAndListPages pins the split endpoints: summary carries
// counters only, list carries paged rows with the same counters.
func TestBanSummaryOmitsRowsAndListPages(t *testing.T) {
	resetTestState(t)
	now := time.Now().UTC()
	activeStore.Clear()
	for i := 0; i < 5; i++ {
		activeStore.Set(banEntry{
			AuthID:     "auth-page-" + strconv.Itoa(i),
			Category:   banCategoryQuota,
			StatusCode: http.StatusTooManyRequests,
			ResetAt:    now.Add(time.Duration(i+1) * time.Hour),
		})
	}

	summary := banSummaryStatus()
	if _, ok := summary["bans"]; ok {
		t.Fatalf("summary must not include rows: %#v", summary)
	}
	if summary["count"].(int) != 5 {
		t.Fatalf("summary count=%v want 5", summary["count"])
	}

	page := banListStatus(2, 1)
	rows, ok := page["bans"].([]map[string]any)
	if !ok || len(rows) != 2 {
		t.Fatalf("list rows=%#v want 2", page["bans"])
	}
	if page["count"].(int) != 5 {
		t.Fatalf("list count=%v want total 5", page["count"])
	}
	// Rows are ordered by reset_at, so offset 1 must skip the earliest entry.
	all := banListStatus(0, 0)["bans"].([]map[string]any)
	if rows[0]["ban_id"] != all[1]["ban_id"] {
		t.Fatalf("offset not applied: got %v want %v", rows[0]["ban_id"], all[1]["ban_id"])
	}
	for _, row := range rows {
		if _, leaked := row["auth_id"]; leaked {
			t.Fatalf("list row leaked raw auth_id: %#v", row)
		}
	}
}

// TestBanListOffsetBeyondTotalReturnsEmpty guards the paging bounds math against
// a slice out-of-range panic.
func TestBanListOffsetBeyondTotalReturnsEmpty(t *testing.T) {
	resetTestState(t)
	activeStore.Clear()
	activeStore.Set(banEntry{AuthID: "auth-only", Category: banCategoryQuota, ResetAt: time.Now().Add(time.Hour)})

	page := banListStatus(10, 50)
	rows, ok := page["bans"].([]map[string]any)
	if !ok {
		t.Fatalf("bans payload malformed: %#v", page["bans"])
	}
	if len(rows) != 0 {
		t.Fatalf("rows=%d want 0 for out-of-range offset", len(rows))
	}
}
