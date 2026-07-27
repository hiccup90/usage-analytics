package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"usage-analytics/cpasdk/pluginabi"
	"usage-analytics/cpasdk/pluginapi"
)

const (
	pluginName            = "usage-analytics"
	pluginDisplayName     = "用量分析"
	pluginVersion         = "0.1.0"
	resourceContentType   = "text/html; charset=utf-8"
	jsonContentType       = "application/json; charset=utf-8"
	managementRoutePrefix = "/plugins/" + pluginName
)

type registration struct {
	SchemaVersion uint32                   `json:"schema_version"`
	Metadata      pluginapi.Metadata       `json:"metadata"`
	Capabilities  registrationCapabilities `json:"capabilities"`
}

type registrationCapabilities struct {
	UsagePlugin   bool `json:"usage_plugin"`
	Scheduler     bool `json:"scheduler"`
	ManagementAPI bool `json:"management_api"`
}

func handleMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodPluginRegister:
		if err := registerPlugin(request); err != nil {
			return nil, err
		}
		return okEnvelope(pluginRegistration())
	case pluginabi.MethodPluginReconfigure:
		if err := reconfigurePlugin(request); err != nil {
			return nil, err
		}
		return okEnvelope(pluginRegistration())
	case pluginabi.MethodUsageHandle:
		return handlePluginMethod(method, request)
	case pluginabi.MethodManagementRegister:
		return okEnvelope(managementRegistration())
	case pluginabi.MethodManagementHandle:
		return handleManagement(request)
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
}

func pluginRegistration() registration {
	return registration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             pluginDisplayName,
			Version:          pluginVersion,
			Author:           "hiccup90",
			GitHubRepository: "https://github.com/hiccup90/usage-analytics",
			ConfigFields: []pluginapi.ConfigField{
				{Name: "data_dir", Type: pluginapi.ConfigFieldTypeString, Description: "用量分析数据目录；也可用 USAGE_ANALYTICS_DATA_DIR 覆盖。"},
				{Name: "retention_days", Type: pluginapi.ConfigFieldTypeInteger, Description: "保留最近多少天的脱敏用量记录，默认 30。"},
				{Name: "queue_size", Type: pluginapi.ConfigFieldTypeInteger, Description: "usage.handle 非阻塞队列容量，默认 8192。"},
				{Name: "flush_interval_ms", Type: pluginapi.ConfigFieldTypeInteger, Description: "后台写入批量 flush 间隔，默认 250ms。"},
				{Name: "recent_limit", Type: pluginapi.ConfigFieldTypeInteger, Description: "内存保留最近脱敏记录数量，默认 1000。"},
				{Name: "failure_body_preview_bytes", Type: pluginapi.ConfigFieldTypeInteger, Description: "失败响应脱敏预览最大字节数，默认 512。"},
				{Name: "store_response_headers", Type: pluginapi.ConfigFieldTypeBoolean, Description: "是否保存白名单响应头，默认 true。"},
				{Name: "enable_cost_estimate", Type: pluginapi.ConfigFieldTypeBoolean, Description: "是否启用成本估算；v0.1.0 暂为占位。"},
			},
		},
		Capabilities: registrationCapabilities{UsagePlugin: true, Scheduler: false, ManagementAPI: true},
	}
}

func managementRegistration() pluginapi.ManagementRegistrationResponse {
	return pluginapi.ManagementRegistrationResponse{
		Routes: []pluginapi.ManagementRoute{
			{Method: http.MethodGet, Path: managementRoutePrefix + "/status", Description: "Get usage analytics plugin status."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/overview", Description: "Get usage KPI overview."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/trends", Description: "Get usage trend series."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/dimensions", Description: "Get usage dimension breakdown."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/filters", Description: "Get available filter options."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/recent", Description: "Get recent redacted usage records."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/providers", Description: "Get provider overview analytics."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/credentials", Description: "Get redacted key and credential analytics."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/failures", Description: "Get failure breakdown analytics."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/alerts", Description: "Get deterministic usage alerts."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/heatmap", Description: "Get usage heatmap analytics."},
			{Method: http.MethodGet, Path: managementRoutePrefix + "/settings", Description: "Get usage analytics settings."},
			{Method: http.MethodPost, Path: managementRoutePrefix + "/settings", Description: "Update usage analytics runtime settings."},
		},
		Resources: []pluginapi.ResourceRoute{
			{Path: "/dashboard", Menu: pluginDisplayName, Description: "CPA 请求量、成功率、Token 与模型维度统计。"},
			{Path: "/api/status", Description: "Read-only usage analytics status for the dashboard resource."},
			{Path: "/api/overview", Description: "Read-only usage KPI overview for the dashboard resource."},
			{Path: "/api/trends", Description: "Read-only usage trend series for the dashboard resource."},
			{Path: "/api/dimensions", Description: "Read-only usage dimension breakdown for the dashboard resource."},
			{Path: "/api/filters", Description: "Read-only usage filter options for the dashboard resource."},
			{Path: "/api/recent", Description: "Read-only recent usage records for the dashboard resource."},
			{Path: "/api/providers", Description: "Read-only provider analytics for the dashboard resource."},
			{Path: "/api/credentials", Description: "Read-only credential analytics for the dashboard resource."},
			{Path: "/api/alerts", Description: "Read-only alert analytics for the dashboard resource."},
			{Path: "/api/heatmap", Description: "Read-only heatmap analytics for the dashboard resource."},
		},
	}
}

func handleManagement(raw []byte) ([]byte, error) {
	var req pluginapi.ManagementRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("decode management request: %w", err)
		}
	}
	return okEnvelope(dispatchManagement(req))
}

func dispatchManagement(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	switch {
	case method == http.MethodGet && matchesResourcePath(req.Path, "/dashboard"):
		return htmlResponse(http.StatusOK, renderUIPage(pluginName))
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/status"):
		return jsonResponse(http.StatusOK, storeStatus())
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/overview"):
		return handleOverview(req)
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/trends"):
		return handleTrends(req)
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/dimensions"):
		return handleDimensions(req)
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/filters"):
		return handleFilters(req)
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/recent"):
		return handleRecent(req)
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/providers"):
		return handleProviders(req)
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/credentials"):
		return handleCredentials(req)
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/alerts"):
		return handleAlerts(req)
	case method == http.MethodGet && matchesResourcePath(req.Path, "/api/heatmap"):
		return handleHeatmap(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/status"):
		return jsonResponse(http.StatusOK, storeStatus())
	case method == http.MethodGet && matchesManagementPath(req.Path, "/overview"):
		return handleOverview(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/trends"):
		return handleTrends(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/dimensions"):
		return handleDimensions(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/filters"):
		return handleFilters(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/recent"):
		return handleRecent(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/providers"):
		return handleProviders(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/credentials"):
		return handleCredentials(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/failures"):
		return handleFailures(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/alerts"):
		return handleAlerts(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/heatmap"):
		return handleHeatmap(req)
	case method == http.MethodGet && matchesManagementPath(req.Path, "/settings"):
		return jsonResponse(http.StatusOK, map[string]any{"ok": true, "settings": settingsPayload(loadedConfig())})
	case method == http.MethodPost && matchesManagementPath(req.Path, "/settings"):
		body := map[string]any{}
		if len(req.Body) > 0 {
			if err := json.Unmarshal(req.Body, &body); err != nil {
				return jsonResponse(http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON body"})
			}
		}
		cfg := updateRuntimeSettings(body)
		return jsonResponse(http.StatusOK, map[string]any{"ok": true, "settings": settingsPayload(cfg)})
	default:
		return jsonResponse(http.StatusNotFound, map[string]any{"ok": false, "error": "not found", "path": req.Path, "method": method})
	}
}

func htmlResponse(statusCode int, body []byte) pluginapi.ManagementResponse {
	return pluginapi.ManagementResponse{StatusCode: statusCode, Headers: http.Header{"Content-Type": []string{resourceContentType}}, Body: body}
}

func jsonResponse(statusCode int, payload any) pluginapi.ManagementResponse {
	raw, err := json.Marshal(payload)
	if err != nil {
		statusCode = http.StatusInternalServerError
		raw = []byte(`{"ok":false,"error":"json marshal failed"}`)
	}
	return pluginapi.ManagementResponse{StatusCode: statusCode, Headers: http.Header{"Content-Type": []string{jsonContentType}}, Body: raw}
}

func matchesManagementPath(path, suffix string) bool {
	path = strings.TrimRight(strings.TrimSpace(path), "/")
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	if !strings.HasPrefix(suffix, "/") {
		suffix = "/" + suffix
	}
	return path == managementRoutePrefix+suffix || path == "/v0/management"+managementRoutePrefix+suffix
}

func matchesResourcePath(path, suffix string) bool {
	path = strings.TrimRight(strings.TrimSpace(path), "/")
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	if !strings.HasPrefix(suffix, "/") {
		suffix = "/" + suffix
	}
	return path == "/v0/resource/plugins/"+pluginName+suffix
}
