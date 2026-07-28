package main

import "time"

// 自动禁用（autoban）相关的类型与常量。
//
// 设计要点（与 grok-inspection 对齐，刻意不沿用 codex-inspection v0.1.20 的
// resolveCPAAuthStatusName 转换逻辑）：
//   - CPA 持久禁用只能通过 Management API PATCH /v0/management/auth-files/status
//     完成，body 直接使用 {"name": <authID>, "disabled": true}，authID 取自
//     UsageRecord.AuthID 原文，不做任何 AuthIndex→文件名转换。那次“转换修复”
//     实测导致自动禁用失效，这里不复用。
//   - usage.handle 是 CPA Usage Manager 单线程调用，必须快速返回：命中后只写
//     本地 ban store + 入有界后台队列，真正的 PATCH 在后台 worker 完成。

const (
	// resetSourceManual 表示永久禁用，等待人工解禁（401/402/403）。
	resetSourceManual = "manual_unban"

	// ban 分类。全 provider 通用，按 HTTP 状态码归类，不依赖上游特定 error code。
	banCategoryQuota         = "quota"          // 429 限额/额度用尽，定时恢复
	banCategoryUnauthorized  = "unauthorized"   // 401 凭证失效，永久等人工
	banCategorySpendingLimit = "spending_limit" // 402 付费/额度封锁，永久等人工
	banCategoryPermission    = "permission"     // 403 权限/封号，永久等人工
	banCategoryManual        = "manual"         // 人工手动禁用
	banCategoryOther         = "other"
)

// banEntry 是一条自动禁用记录。AuthID 是 CPA 的 auth 标识（PATCH name），
// 不是 API key/token；与 grok-inspection 的落盘口径一致。
type banEntry struct {
	AuthID   string `json:"auth_id"`
	Provider string `json:"provider,omitempty"`
	// Category 是按 HTTP 状态码归一化后的分类，UI 与恢复逻辑都以它为准。
	Category string `json:"category"`
	// StatusCode 是触发禁用的 HTTP 状态码（429/401/402/403）。
	StatusCode int `json:"status_code,omitempty"`
	// ErrorCode 是上游返回的、已脱敏的 error code（可能为空），仅供展示诊断。
	ErrorCode   string    `json:"error_code,omitempty"`
	BannedAt    time.Time `json:"banned_at"`
	ResetAt     time.Time `json:"reset_at"`
	ResetSource string    `json:"reset_source"`
	TraceID     string    `json:"trace_id,omitempty"`
	// CpaSynced 为 true 表示最近一次 CPA disable/enable PATCH 成功；false 表示
	// 本地 ban 已生效但 CPA 侧可能仍启用，等待后台队列/恢复循环重试。
	CpaSynced bool `json:"cpa_synced"`
	// Revision 是 store 内部的 CAS 令牌，恢复/解禁只删除 revision 匹配的条目。
	Revision uint64 `json:"revision,omitempty"`
	// CpaSyncError 是最近一次 CPA 同步失败信息（永不含凭据）。
	CpaSyncError string `json:"cpa_sync_error,omitempty"`
}

// isManualBan 报告该条禁用是否为永久“等人工”类型（不参与定时恢复）。
func (e banEntry) isManualBan() bool {
	return e.ResetSource == resetSourceManual
}
