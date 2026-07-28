# Usage Analytics

> [中文](README.md) | **English**

CPA (CLIProxyAPI) usage analytics plugin. It consumes `usage.handle` records, stores redacted usage events, and provides an embedded dashboard for requests, success rate, tokens, trends, model/provider breakdowns, credential analytics, heatmaps, recent redacted records, and auto-disable status.

Version: `0.2.0` · Menu: **Usage Analytics**

## Features

- KPI overview: requests, success rate, failures, total/input/output/cache tokens
- Trend charts for requests and tokens
- Dimension breakdowns for model, provider, client key, credential, and status
- Filters for time range, bucket, search, model, key, provider, and status
- Recent request table with redacted summaries only
- Auto-disable pool: 429 timed restore by response headers/fallback window; 401/402/403 remain disabled until manual unban
- Daily JSONL persistence with 30-day retention by default
- Non-blocking ingestion: when the queue is full, analytics records are dropped without blocking CPA requests

## Install

### Plugin store install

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

Restart CPA, install **Usage Analytics** from the plugin store, and upgrade from future GitHub Releases.

### Manual install

Download the package for your platform from [Releases](https://github.com/hiccup90/usage-analytics/releases):

| Platform | File |
|----------|------|
| Linux amd64 | `usage-analytics_*_linux_amd64.zip` |
| Linux arm64 | `usage-analytics_*_linux_arm64.zip` |
| FreeBSD amd64 | `usage-analytics_*_freebsd_amd64.zip` |
| Windows amd64 | `usage-analytics_*_windows_amd64.zip` |
| macOS arm64 | `usage-analytics_*_darwin_arm64.zip` |

Extract the plugin binary into your CPA plugins directory:

```text
usage-analytics.so      # Linux / FreeBSD
usage-analytics.dll     # Windows
usage-analytics.dylib   # macOS
```

## Data directory

Default data directory:

```text
/CLIProxyAPI/plugins/data/usage-analytics/
  salt
  events/YYYY-MM-DD.jsonl
  bans.json
```

This path is normally inside the mapped CPA plugins directory, so Docker deployments only need to persist `/CLIProxyAPI/plugins` to see plugin data. You can still override it with:

```bash
USAGE_ANALYTICS_DATA_DIR=/data/usage-analytics
```

## Privacy

- Raw client keys are never stored.
- Tokens and sensitive request headers are never stored.
- Client keys are displayed as `key:<hash>`.
- Credentials are displayed as `auth:<hash>` or a non-sensitive auth index.
- Failure bodies are redacted and truncated.
- Response headers are allowlisted.

## Configuration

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

`enable_cost_estimate` is currently a placeholder and does not show real costs.

Auto-disable settings:

- `autoban_enabled`: enables auto-disable, default `false`.
- `autoban_on_403`: whether 403 triggers a permanent disable, default `true`; content-safety/policy-block 403 responses are exempted.
- `fallback_hours`: fallback cooldown hours for 429 responses without reset headers, default `24`.
- `persist_state`: persists ban state to `data_dir/bans.json`, default `true`.

The dashboard “CPA panel password / Management Key” is only cached in plugin process memory or read from `MANAGEMENT_PASSWORD` / `CPA_MANAGEMENT_KEY`. It is never written to config, logs, or disk.

## Build

```bash
go test ./... -count=1
bash build.sh
```

## License

MIT
