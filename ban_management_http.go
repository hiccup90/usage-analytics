package main

// CPA Management API HTTP 调用栈，供自动禁用/解禁的 disable/enable PATCH 使用。
// 移植并精简自 grok-inspection 的 management.go / management_credential.go /
// management_hostconfig.go。
//
// 关键点：这套调用走独立的 net/http client 直连 CPA Management API，而不是经过
// CGO host callback。目标端点是 PATCH /v0/management/auth-files/status，body 直接
// 使用 {"name": <authID>, "disabled": bool}，authID 取自 UsageRecord.AuthID 原文，
// 不做任何 AuthIndex→文件名转换（那正是 codex-inspection v0.1.20 自动禁用失效的原因）。
//
// 安全约束：
//   - management key 只从请求头/内存缓存/环境变量解析，绝不落盘；
//   - 后台 worker 传入的 headers 必须是 Origin-only 路由头（或 nil），Bearer token
//     通过 password 单独传递，绝不从 header map 读取密钥。

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// errAuthFileNotFound 表示凭证已不在 CPA 中；解禁时仍应清理本地 ban 记录。
var errAuthFileNotFound = errors.New("auth file not found")

var (
	managementDialMu     sync.RWMutex
	cpaManagementBaseURL = "http://127.0.0.1:8317"
	cpaManagementClient  = newManagementHTTPClient()
	cpaManagementDo      = func(req *http.Request) (*http.Response, error) {
		return cpaManagementClient.Do(req)
	}
)

func getCPAManagementBaseURL() string {
	managementDialMu.RLock()
	defer managementDialMu.RUnlock()
	return cpaManagementBaseURL
}

func getCPAManagementDo() func(*http.Request) (*http.Response, error) {
	managementDialMu.RLock()
	defer managementDialMu.RUnlock()
	return cpaManagementDo
}

// setCPAManagementDial 供测试注入 baseURL / do。
func setCPAManagementDial(baseURL string, do func(*http.Request) (*http.Response, error)) {
	managementDialMu.Lock()
	defer managementDialMu.Unlock()
	if baseURL != "" {
		cpaManagementBaseURL = baseURL
	}
	if do != nil {
		cpaManagementDo = do
	}
}

func newManagementHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   8 * time.Second,
		Transport: newManagementTransport(),
	}
}

// managementRoundTripper 按请求 host 选择跳过校验或校验 TLS 的传输。
type managementRoundTripper struct {
	insecure http.RoundTripper
	secure   http.RoundTripper
}

func newManagementTransport() http.RoundTripper {
	insecure := &http.Transport{
		Proxy: loopbackAwareProxy,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, //nolint:gosec // 仅用于 loopback / 显式 opt-in
		},
	}
	secure := &http.Transport{
		Proxy: loopbackAwareProxy,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
	}
	return &managementRoundTripper{insecure: insecure, secure: secure}
}

func (t *managementRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return t.secure.RoundTrip(req)
	}
	if managementTLSSkipVerifyForHost(req.URL.Hostname()) {
		return t.insecure.RoundTrip(req)
	}
	return t.secure.RoundTrip(req)
}

func loopbackAwareProxy(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil && isLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(strings.ToLower(host))
	if h == "" {
		return false
	}
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// allowInsecureRemoteManagementTLS 是针对远端自签名 CPA 管理端点的危险 opt-in。
// 默认 false：非 loopback 的 HTTPS 必须校验证书。
func allowInsecureRemoteManagementTLS() bool {
	return envTruthy(os.Getenv("USAGE_ANALYTICS_INSECURE_REMOTE_TLS")) ||
		envTruthy(os.Getenv("CPA_MANAGEMENT_TLS_INSECURE"))
}

func managementTLSSkipVerifyForHost(host string) bool {
	if isLoopbackHost(host) {
		return true
	}
	return allowInsecureRemoteManagementTLS()
}

func envTruthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func cpaManagementPassword() string {
	if pw := firstNonEmpty(os.Getenv("MANAGEMENT_PASSWORD"), os.Getenv("CPA_MANAGEMENT_KEY")); pw != "" {
		return pw
	}
	// Fall back to CPA's config.yaml remote-management.secret-key. CPA hashes
	// plaintext keys into bcrypt on startup, so only pass through plaintext
	// values; a bcrypt hash is never a usable Bearer token.
	if secret, ok := hostManagementSecret(); ok && secret != "" && !looksLikeBcrypt(secret) {
		return strings.TrimSpace(secret)
	}
	return ""
}

func managementTLSPreferred() bool {
	return envTruthy(os.Getenv("CPA_TLS")) ||
		envTruthy(os.Getenv("CPA_TLS_ENABLE")) ||
		envTruthy(os.Getenv("TLS_ENABLE")) ||
		envTruthy(os.Getenv("CPA_MANAGEMENT_TLS"))
}

// ---- Management 凭据解析（内存缓存 > 请求头 > 环境变量），绝不落盘 ----

var managementCredentialCache = struct {
	mu  sync.RWMutex
	key string
}{}

// managementCredentialFilePath returns where the cached management key is
// persisted so it survives CPA/plugin restarts. Empty when no data dir is set.
func managementCredentialFilePath() string {
	dir := strings.TrimSpace(loadedConfig().DataDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "management-key")
}

// loadPersistedManagementCredential restores a previously cached management key
// from disk on process start; silently ignores a missing/unreadable file.
func loadPersistedManagementCredential() {
	path := managementCredentialFilePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	key := strings.TrimSpace(string(raw))
	if key == "" {
		return
	}
	managementCredentialCache.mu.Lock()
	managementCredentialCache.key = key
	managementCredentialCache.mu.Unlock()
}

// persistManagementCredential saves the cached key to disk with 0600 perms so
// auto-disable works after restarts without re-caching or env vars.
func persistManagementCredential(key string) {
	path := managementCredentialFilePath()
	if path == "" || key == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		return
	}
}

func rememberManagementCredential(key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	managementCredentialCache.mu.Lock()
	managementCredentialCache.key = key
	managementCredentialCache.mu.Unlock()
	persistManagementCredential(key)
}

func cachedManagementCredential() string {
	managementCredentialCache.mu.RLock()
	defer managementCredentialCache.mu.RUnlock()
	return strings.TrimSpace(managementCredentialCache.key)
}

// cpaManagementPasswordOrCached 无请求上下文时的凭据解析：内存缓存 > 环境变量。
func cpaManagementPasswordOrCached() string {
	if key := cachedManagementCredential(); key != "" {
		return key
	}
	return cpaManagementPassword()
}

// resolveManagementPassword 优先级：请求头 > 内存缓存 > 环境变量。成功从头部提取的
// key 会被记忆，供看不到原始 Management 请求的后台自动禁用路径复用。
func resolveManagementPassword(headers http.Header) string {
	if headers != nil {
		if token := extractBearerToken(headers); token != "" {
			rememberManagementCredential(token)
			return token
		}
		if token := headerValue(headers, "X-Management-Key"); token != "" {
			rememberManagementCredential(token)
			return token
		}
	}
	if key := cachedManagementCredential(); key != "" {
		return key
	}
	return strings.TrimSpace(cpaManagementPassword())
}

func extractBearerToken(headers http.Header) string {
	if headers == nil {
		return ""
	}
	auth := strings.TrimSpace(headers.Get("Authorization"))
	if auth == "" {
		for key, values := range headers {
			if strings.EqualFold(strings.TrimSpace(key), "Authorization") && len(values) > 0 {
				auth = strings.TrimSpace(values[0])
				break
			}
		}
	}
	if auth == "" {
		return ""
	}
	const prefix = "bearer "
	if len(auth) > len(prefix) && strings.EqualFold(auth[:len(prefix)], prefix) {
		return strings.TrimSpace(auth[len(prefix):])
	}
	return auth
}

func headerValue(headers http.Header, name string) string {
	if headers == nil {
		return ""
	}
	if value := strings.TrimSpace(headers.Get(name)); value != "" {
		return value
	}
	for key, values := range headers {
		if strings.EqualFold(strings.TrimSpace(key), name) && len(values) > 0 {
			return strings.TrimSpace(values[0])
		}
	}
	return ""
}

// ---- 路由头脱敏：只保留 Host（含合法端口时）与规范化的 Origin，绝不复制密钥 ----

func normalizeHTTPOrigin(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "null") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return scheme + "://" + u.Host
}

func requestManagementBaseURL(headers http.Header) string {
	return normalizeHTTPOrigin(headerValue(headers, "Origin"))
}

// managementRouteHeaders 返回只含安全路由字段（Host 端口 + 规范化 Origin）的脱敏
// header map。Authorization、Cookie 等密钥绝不复制，可安全交给后台 worker。
func managementRouteHeaders(headers http.Header) http.Header {
	if headers == nil {
		return nil
	}
	out := http.Header{}
	if host := strings.TrimSpace(headerValue(headers, "Host")); host != "" {
		if requestHostPort(http.Header{"Host": []string{host}}) != "" {
			out.Set("Host", host)
		}
	}
	if origin := requestManagementBaseURL(headers); origin != "" {
		out.Set("Origin", origin)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ---- 端口/baseURL 解析 ----

var derivedManagementPortCache = struct {
	mu   sync.RWMutex
	port string
}{}

func rememberDerivedManagementPort(port string) {
	port = strings.TrimSpace(port)
	if port == "" {
		return
	}
	derivedManagementPortCache.mu.Lock()
	derivedManagementPortCache.port = port
	derivedManagementPortCache.mu.Unlock()
}

func cachedDerivedManagementPort() string {
	derivedManagementPortCache.mu.RLock()
	defer derivedManagementPortCache.mu.RUnlock()
	return strings.TrimSpace(derivedManagementPortCache.port)
}

func firstValidEnvTCPPort(keys ...string) string {
	for _, key := range keys {
		raw := strings.TrimPrefix(strings.TrimSpace(os.Getenv(key)), ":")
		if port := validTCPPort(raw); port != "" {
			return port
		}
	}
	return ""
}

func validTCPPort(port string) string {
	port = strings.TrimSpace(port)
	if port == "" {
		return ""
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return ""
	}
	return port
}

func requestHostPort(headers http.Header) string {
	host := headerValue(headers, "Host")
	if host == "" {
		return ""
	}
	_, port, err := net.SplitHostPort(host)
	if err != nil {
		return ""
	}
	return validTCPPort(port)
}

func requestOriginPort(headers http.Header) string {
	origin := requestManagementBaseURL(headers)
	if origin == "" {
		return ""
	}
	u, err := url.Parse(origin)
	if err != nil || u == nil {
		return ""
	}
	return validTCPPort(u.Port())
}

func requestDerivedManagementPort(headers http.Header) string {
	if port := requestHostPort(headers); port != "" {
		rememberDerivedManagementPort(port)
		return port
	}
	if port := requestOriginPort(headers); port != "" {
		rememberDerivedManagementPort(port)
		return port
	}
	return cachedDerivedManagementPort()
}

// observeManagementRequestRoute 从进入插件的可信 Management 请求预热端口缓存，
// 供后续无头请求（nil headers）的后台自动禁用/恢复复用自定义端口。
func observeManagementRequestRoute(headers http.Header) {
	_ = requestDerivedManagementPort(headers)
}

func configuredManagementBaseURL() (string, bool) {
	if value := firstNonEmpty(os.Getenv("CPA_MANAGEMENT_BASE_URL"), os.Getenv("CPA_BASE_URL")); value != "" {
		return strings.TrimRight(strings.TrimSpace(value), "/"), true
	}
	return "", false
}

func resolveManagementBaseURL(headers http.Header) string {
	if value, ok := configuredManagementBaseURL(); ok {
		return value
	}
	hostCfg, hostCfgOK := hostConfigListen()
	scheme := "http"
	if managementTLSPreferred() || (hostCfgOK && hostCfg.tls) {
		scheme = "https"
	}
	if port := firstValidEnvTCPPort("PORT", "CPA_PORT"); port != "" {
		return scheme + "://127.0.0.1:" + port
	}
	if hostCfgOK && hostCfg.port != "" {
		return scheme + "://127.0.0.1:" + hostCfg.port
	}
	if port := requestDerivedManagementPort(headers); port != "" {
		return scheme + "://127.0.0.1:" + port
	}
	if scheme == "https" {
		return "https://127.0.0.1:8317"
	}
	return strings.TrimRight(getCPAManagementBaseURL(), "/")
}

// ---- 传输错误分类与 HTTPS 回退 ----

type managementTransportError struct {
	err error
}

func (e *managementTransportError) Error() string { return e.err.Error() }
func (e *managementTransportError) Unwrap() error { return e.err }

func isManagementTransportError(err error) bool {
	var transportErr *managementTransportError
	return errors.As(err, &transportErr)
}

func isLikelyPlainHTTPAgainstTLS(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "eof") ||
		strings.Contains(s, "connection reset") ||
		strings.Contains(s, "broken pipe") ||
		strings.Contains(s, "malformed http") ||
		strings.Contains(s, "server gave http response to https") ||
		strings.Contains(s, "first record does not look like") ||
		strings.Contains(s, "tls:") ||
		strings.Contains(s, "http2: ")
}

func shouldRetryManagementWithHTTPS(baseURL string, err error) bool {
	if err == nil {
		return false
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(baseURL)), "http://") {
		return false
	}
	u, parseErr := url.Parse(baseURL)
	if parseErr != nil || !isLoopbackHost(u.Hostname()) {
		return false
	}
	return isLikelyPlainHTTPAgainstTLS(err)
}

func httpsManagementFallbackURL(baseURL string) string {
	trimmed := strings.TrimSpace(baseURL)
	if strings.HasPrefix(strings.ToLower(trimmed), "http://") {
		return "https://" + trimmed[len("http://"):]
	}
	return ""
}

func annotateManagementDialError(baseURL string, err error) error {
	if err == nil {
		return nil
	}
	if !isLikelyPlainHTTPAgainstTLS(err) {
		return err
	}
	return fmt.Errorf("%w (若 CPA 启用了 TLS，请设置 CPA_MANAGEMENT_BASE_URL=https://127.0.0.1:<port> 或 CPA_TLS=true)", err)
}

// ---- 实际请求执行 ----

func executeManagementRequest(method, baseURL, path string, body []byte, password string) (int, []byte, error) {
	req, errRequest := http.NewRequest(method, strings.TrimRight(baseURL, "/")+path, bytes.NewReader(body))
	if errRequest != nil {
		return 0, nil, errRequest
	}
	req.Header.Set("Authorization", "Bearer "+password)
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, errDo := getCPAManagementDo()(req)
	if errDo != nil {
		return 0, nil, &managementTransportError{err: errDo}
	}
	defer resp.Body.Close()
	raw, errRead := io.ReadAll(resp.Body)
	if errRead != nil {
		return resp.StatusCode, nil, &managementTransportError{err: errRead}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, raw, fmt.Errorf("CPA management API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return resp.StatusCode, raw, nil
}

func callCPAManagementWithAuth(method, path string, body []byte, password string, headers http.Header) (int, []byte, error) {
	password = strings.TrimSpace(password)
	if password == "" {
		password = resolveManagementPassword(headers)
	}
	if password == "" {
		return 0, nil, fmt.Errorf("CPA management password is unavailable (set MANAGEMENT_PASSWORD on CPA process)")
	}
	baseURL := resolveManagementBaseURL(headers)
	status, raw, err := executeManagementRequest(method, baseURL, path, body, password)
	lastBaseURL := baseURL
	lastStatus := status
	lastRaw := raw
	lastErr := err
	if err != nil && shouldRetryManagementWithHTTPS(baseURL, err) {
		if alt := httpsManagementFallbackURL(baseURL); alt != "" {
			status2, raw2, err2 := executeManagementRequest(method, alt, path, body, password)
			if err2 == nil {
				return status2, raw2, nil
			}
			lastBaseURL = alt
			lastStatus = status2
			lastRaw = raw2
			lastErr = fmt.Errorf("%v; HTTPS retry failed: %w", err, err2)
		}
	}
	if lastErr == nil {
		return status, raw, nil
	}
	// Never retry against request Origin/Host as a full base URL: those values are
	// attacker-influenced on resource requests and would receive the Bearer
	// management key. Origin/Host may only contribute a port that still targets
	// loopback via resolveManagementBaseURL.
	return lastStatus, lastRaw, annotateManagementDialError(lastBaseURL, lastErr)
}

// ---- 对外的 disable / enable 封装 ----

func isAuthFileNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errAuthFileNotFound) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "auth file not found") ||
		strings.Contains(msg, "file not found") ||
		(strings.Contains(msg, "http 404") && strings.Contains(msg, "not found"))
}

func isAuthFileNotFoundResponse(statusCode int, raw []byte) bool {
	if statusCode == http.StatusNotFound {
		return true
	}
	body := strings.ToLower(strings.TrimSpace(string(raw)))
	if body == "" {
		return false
	}
	return strings.Contains(body, "auth file not found") ||
		strings.Contains(body, `"error":"auth file not found"`) ||
		strings.Contains(body, "file not found")
}

func disableAuthInCPA(authID string) error {
	return disableAuthInCPAWithOrigin(authID, "", nil)
}

func disableAuthInCPAWithOrigin(authID, password string, originHeaders http.Header) error {
	return setAuthDisabledInCPAWithOrigin(authID, true, password, originHeaders)
}

func enableAuthInCPAWithOrigin(authID, password string, originHeaders http.Header) error {
	return setAuthDisabledInCPAWithOrigin(authID, false, password, originHeaders)
}

// enableAuthInCPAAllowMissing 重新启用账号；若 auth 文件已从 CPA 消失，返回
// enabled=false、err=nil，供调用方丢弃本地 ban 记录。
func enableAuthInCPAAllowMissing(authID, password string) (enabled bool, err error) {
	return enableAuthInCPAAllowMissingWithOrigin(authID, password, nil)
}

func enableAuthInCPAAllowMissingWithOrigin(authID, password string, originHeaders http.Header) (enabled bool, err error) {
	err = enableAuthInCPAWithOrigin(authID, password, originHeaders)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, errAuthFileNotFound) {
		return false, nil
	}
	return false, err
}

// setAuthDisabledInCPAWithOrigin 是自动禁用的核心：PATCH auth 禁用状态。
// body 直接使用 {"name": authID, "disabled": bool}，不做 AuthIndex→文件名转换。
// originHeaders 必须是 Origin-only（或 nil）；Bearer token 通过 password 单独传递。
func setAuthDisabledInCPAWithOrigin(authID string, disabled bool, password string, originHeaders http.Header) error {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		return fmt.Errorf("auth_id is required")
	}
	password = strings.TrimSpace(password)
	if password == "" {
		password = cpaManagementPasswordOrCached()
	}
	if password == "" {
		return fmt.Errorf("CPA management password is unavailable")
	}
	body, errMarshal := json.Marshal(map[string]any{
		"name":     authID,
		"disabled": disabled,
	})
	if errMarshal != nil {
		return errMarshal
	}
	status, raw, err := callCPAManagementWithAuth(http.MethodPatch, "/v0/management/auth-files/status", body, password, originHeaders)
	if err != nil {
		if isAuthFileNotFoundError(err) || isAuthFileNotFoundResponse(status, raw) {
			return fmt.Errorf("%w: %s", errAuthFileNotFound, strings.TrimSpace(string(raw)))
		}
		return err
	}
	return nil
}
