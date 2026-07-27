# Usage Analytics

> [中文](README.md) | **English**

CPA (CLIProxyAPI) usage analytics plugin. It consumes `usage.handle` records, stores redacted usage events, and provides an embedded dashboard for requests, success rate, tokens, trends, model/provider breakdowns, and recent redacted records.

Version: `0.1.0` · Menu: **Usage Analytics**

## Features

- KPI overview: requests, success rate, failures, total/input/output/cache tokens
- Trend charts for requests and tokens
- Dimension breakdowns for model, provider, client key, credential, and status
- Filters for time range, bucket, search, model, key, provider, and status
- Recent request table with redacted summaries only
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
data/usage-analytics/
```

For Docker deployments, mount a persistent directory and set:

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

## Build

```bash
go test ./... -count=1
bash build.sh
```

## License

MIT
