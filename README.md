# Usage Analytics

> **中文** | [English](README.en.md)

CPA（CLIProxyAPI）用量分析插件：通过 `usage.handle` 实时采集脱敏用量记录，在管理页展示请求数、成功率、Token、趋势分析、模型分析、Provider 概览、客户端 Key 分析、凭证分析、用量热力图和最近请求摘要。

版本：`0.2.1` · 菜单：**用量分析**

## 功能

- 总览 KPI：请求数、成功率、失败数、总 Token、输入/输出/缓存 Token
- 趋势图：请求趋势、Token 趋势、成功/失败、延迟和 Token 结构
- 维度分析：模型、Provider、客户端 Key、凭证、状态等 TopN
- Provider 概览：按 Provider 聚合请求占比、成功率、Token 和平均延迟
- 客户端 Key / 凭证分析：仅展示脱敏 ref 或非敏感 auth index
- 用量热力图：星期 × 小时请求分布
- 筛选：时间范围、粒度、搜索、模型、Key、Provider、凭证、状态
- 最近请求表：仅展示最近 160 条脱敏摘要，表格区域独立滚动
- 自动禁用池：429 按恢复头/兜底窗口定时恢复；401/402/403 永久禁用等待手动解禁；禁用状态持久化到 `bans.json`
- JSONL 分日持久化，默认保留 30 天
- 非阻塞采集：队列满时丢弃分析记录，不影响 CPA 请求链路

## 安装

### 插件商店安装（推荐）

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/hiccup90/usage-analytics/main/registry.json"
  configs:
    usage-analytics:
      enabled: true
      priority: 1
```

重启 CPA 后，在插件商店安装 **Usage Analytics**。后续本仓库发布新 Release 后可在插件商店升级。

### 手动安装

从 [Releases](https://github.com/hiccup90/usage-analytics/releases) 下载对应平台压缩包：

| 平台 | 文件 |
|------|------|
| Linux amd64 | `usage-analytics_*_linux_amd64.zip` |
| Linux arm64 | `usage-analytics_*_linux_arm64.zip` |
| FreeBSD amd64 | `usage-analytics_*_freebsd_amd64.zip` |
| Windows amd64 | `usage-analytics_*_windows_amd64.zip` |
| macOS arm64 | `usage-analytics_*_darwin_arm64.zip` |

解压后放入 CPA 插件目录：

```text
usage-analytics.so      # Linux / FreeBSD
usage-analytics.dll     # Windows
usage-analytics.dylib   # macOS
```

启用配置：

```yaml
plugins:
  enabled: true
  configs:
    usage-analytics:
      enabled: true
      priority: 1
```

## 数据目录

默认数据目录：

```text
/CLIProxyAPI/plugins/data/usage-analytics/
```

该路径通常位于 CPA 插件目录映射内，Docker 部署只要持久化 `/CLIProxyAPI/plugins` 即可看到插件数据。也可以用环境变量覆盖：

```bash
USAGE_ANALYTICS_DATA_DIR=/data/usage-analytics
```

目录结构：

```text
/CLIProxyAPI/plugins/data/usage-analytics/
  salt
  events/YYYY-MM-DD.jsonl
  bans.json
```

## 安全说明

- 不保存原始 API Key。
- 不保存 token 或敏感请求头。
- 客户端 Key 显示为 `key:<hash>`。
- 凭证显示为 `auth:<hash>` 或非敏感 auth index。
- 失败响应只保存脱敏且截断后的 preview。
- 响应头只保留白名单字段。

## 配置项

```yaml
plugins:
  configs:
    usage-analytics:
      enabled: true
      priority: 1
      retention_days: 30
      queue_size: 8192
      flush_interval_ms: 250
      recent_limit: 1000
      failure_body_preview_bytes: 512
      store_response_headers: true
      enable_cost_estimate: false
      autoban_enabled: false
      autoban_on_403: true
      fallback_hours: 24
      persist_state: true
```

`enable_cost_estimate` 当前为占位，暂不展示实际金额。

自动禁用相关配置：

- `autoban_enabled`：是否启用自动禁用，默认 `false`。
- `autoban_on_403`：403 是否触发永久禁用，默认 `true`；内容审查/安全拦截类 403 会被豁免。
- `fallback_hours`：429 响应没有恢复头时的兜底冷却小时数，默认 `24`。
- `persist_state`：是否把禁用状态写入 `data_dir/bans.json`，默认 `true`。

管理页的 “CPA 面板密码 / Management Key” 只缓存在插件进程内存或读取环境变量 `MANAGEMENT_PASSWORD` / `CPA_MANAGEMENT_KEY`，不会写入配置、日志或磁盘。

## 构建

```bash
go test ./... -count=1
bash build.sh
```

## License

MIT
