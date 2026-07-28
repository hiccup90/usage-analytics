package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"usage-analytics/cpasdk/pluginapi"
)

// handleBanUnban is the operator manual unban endpoint (POST /bans/unban).
// Body: {"ban_id": "<redacted ban ref>"}. The management password is resolved
// from the request headers (Bearer / X-Management-Key) or the in-memory / env
// cache; it is never persisted to disk. Records the request Host/Origin route so
// the CPA PATCH targets the right base URL.
//
// Only ban_id is accepted: the raw CPA auth file name is never returned by any
// endpoint, so callers have no legitimate source for it, and refusing it keeps
// this route unable to touch anything outside the plugin's own ban pool.
func handleBanUnban(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	observeManagementRequestRoute(req.Headers)
	var body struct {
		BanID string `json:"ban_id"`
	}
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return jsonResponse(http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body"})
		}
	}
	banID := strings.TrimSpace(body.BanID)
	if banID == "" {
		return jsonResponse(http.StatusBadRequest, map[string]any{"ok": false, "error": "missing ban_id"})
	}
	authID := resolveBanAuthID(banID)
	if authID == "" {
		return jsonResponse(http.StatusNotFound, map[string]any{"ok": false, "ban_id": banID, "error": "ban entry not found"})
	}
	password := resolveManagementPassword(req.Headers)
	if password == "" {
		return jsonResponse(http.StatusUnauthorized, map[string]any{"ok": false, "error": "missing management key"})
	}
	enabled, removed, err := unbanOneAccount(authID, password, req.Headers)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, errUnbanSupersededByNewerBan) {
			status = http.StatusConflict
		} else if errors.Is(err, errBanEntryNotFound) {
			status = http.StatusNotFound
		}
		return jsonResponse(status, map[string]any{
			"ok":      false,
			"ban_id":  banID,
			"error":   sanitizeCPASyncError(err),
			"enabled": enabled,
			"removed": removed,
		})
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":      true,
		"ban_id":  banID,
		"enabled": enabled,
		"removed": removed,
	})
}

// resolveBanAuthID maps the redacted ban_id back to the CPA auth file name.
// ban_id is derived from the same salt-backed HMAC refs as usage analytics, so
// neither Resource nor Management reads ever expose the raw auth file name.
func resolveBanAuthID(banID string) string {
	banID = strings.TrimSpace(banID)
	if banID == "" {
		return ""
	}
	salt := currentAnalyticsSalt()
	for _, entry := range activeStore.All() {
		if hmacRef("ban", entry.AuthID, salt) == banID {
			return entry.AuthID
		}
	}
	return ""
}

// handleBanCredential caches the CPA Management password in plugin memory for
// the current process only. It intentionally never writes the secret to config
// or disk; operators can alternatively provide MANAGEMENT_PASSWORD /
// CPA_MANAGEMENT_KEY in the CPA process environment.
func handleBanCredential(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	observeManagementRequestRoute(req.Headers)
	var body struct {
		ManagementKey string `json:"management_key"`
		Password      string `json:"password"`
	}
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return jsonResponse(http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body"})
		}
	}
	password := firstNonEmpty(body.ManagementKey, body.Password, extractBearerToken(req.Headers), headerValue(req.Headers, "X-Management-Key"))
	if password == "" {
		password = cpaManagementPasswordOrCached()
	}
	if password == "" {
		return jsonResponse(http.StatusUnauthorized, map[string]any{"ok": false, "error": "missing management key"})
	}
	rememberManagementCredential(password)

	queued := 0
	for _, entry := range activeStore.UnsyncedCPA() {
		if enqueueBanDispose(entry.AuthID, entry.Revision) {
			queued++
		}
	}
	return jsonResponse(http.StatusOK, map[string]any{"ok": true, "cached": true, "queued_unsynced": queued})
}

// errUnbanSupersededByNewerBan is returned when a newer ban landed for the same
// auth while an operator unban was mid-flight: CPA is re-disabled to stay aligned
// and the caller must surface the conflict (the account remains banned).
var (
	errUnbanSupersededByNewerBan = errors.New("unban superseded by a newer ban")
	errBanEntryNotFound          = errors.New("ban entry not found")
)

// unbanOneAccount enables one auth in CPA and drops the matching local ban.
// Synchronous operator path (no bulk async job): usage-analytics ban pools are
// small and the Management call already runs off the single-threaded usage path.
//
// Returns:
//   - enabled: CPA reported the auth file present and re-enabled (false = missing)
//   - removed: the local ban row was deleted (true unban success for this id)
//   - err: enable failed, or a newer concurrent ban forced a re-disable
func unbanOneAccount(authID, password string, originHeaders http.Header) (enabled bool, removed bool, err error) {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		return false, false, fmt.Errorf("missing_auth_id")
	}
	// Detach Host/Origin route context; never retain a live request header map.
	originHeaders = managementRouteHeaders(originHeaders)

	entry, hadEntry := activeStore.Get(authID)
	if !hadEntry {
		return false, false, errBanEntryNotFound
	}
	expectedRev := entry.Revision
	var keptNewer bool
	var errEnable, errRedisable error
	_ = withAuthOp(authID, func() error {
		enabled, errEnable = enableAuthInCPAAllowMissingWithOrigin(authID, password, originHeaders)
		if errEnable != nil {
			return errEnable
		}
		removed, keptNewer, errRedisable = commitUnbanAfterEnable(authID, expectedRev, hadEntry, password, originHeaders)
		return errRedisable
	})
	if errEnable != nil {
		return false, false, errEnable
	}
	if errRedisable != nil {
		// Persist the re-disable's sync-state change regardless of outcome.
		if err := saveActiveStoreErr(); err != nil {
			return false, false, fmt.Errorf("%v; also failed to persist ban state: %w", errRedisable, err)
		}
		if errors.Is(errRedisable, errUnbanSupersededByNewerBan) {
			return false, false, errUnbanSupersededByNewerBan
		}
		return false, false, fmt.Errorf("re-disable after concurrent ban: %w", errRedisable)
	}
	_ = keptNewer
	if err := saveActiveStoreErr(); err != nil {
		return enabled && removed, removed, fmt.Errorf("unbanned in CPA but failed to persist ban state: %w", err)
	}
	return enabled && removed, removed, nil
}

// commitUnbanAfterEnable performs the CAS delete of the local ban after a
// successful CPA enable. If a newer ban landed for the same auth during the
// enable call, it is kept and CPA is re-disabled so local/CPA stay aligned.
func commitUnbanAfterEnable(authID string, expectedRev uint64, hadEntry bool, password string, originHeaders http.Header) (removed bool, keptNewer bool, err error) {
	if !hadEntry {
		return false, false, nil
	}
	// Atomic delete-or-observe: closes the Get->DeleteIf race where a newer ban
	// lands between the two and would leave CPA enabled with no re-disable.
	deleted, current, present := activeStore.DeleteIfOrCurrent(authID, expectedRev)
	if deleted {
		markBanStoreDirty()
		return true, false, nil
	}
	if !present {
		return false, false, nil
	}
	_ = current
	// Live row has a different revision (newer concurrent ban): re-disable in CPA.
	if errDisable := disableAuthInCPAWithOrigin(authID, password, originHeaders); errDisable != nil {
		activeStore.UpdateCpaSyncState(authID, false, sanitizeCPASyncError(errDisable))
		markBanStoreDirty()
		return false, true, errDisable
	}
	activeStore.UpdateCpaSyncState(authID, true, "")
	markBanStoreDirty()
	return false, true, errUnbanSupersededByNewerBan
}
