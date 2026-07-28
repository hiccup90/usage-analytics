package main

const uiDocHead = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>用量分析</title>
<style>
`

const uiDocMid = `
</style>
</head>
<body>
<div class="app-shell">
  <header class="ua-hero">
    <div class="ua-hero-main">
      <div class="eyebrow">Usage Analytics</div>
      <h1>用量分析</h1>
      <p>参考 CPAMP 面板的信息架构，观察 CPA 请求量、成功率、Token、模型、Provider、客户端 Key 与凭证维度。</p>
      <div class="status-line">
        <span class="status-dot" id="healthDot"></span>
        <span id="healthText">正在读取插件状态</span>
        <span class="divider"></span>
        <span id="lastUpdated">尚未刷新</span>
      </div>
    </div>
    <div class="hero-actions">
      <span class="pill" id="bucketLabel" title="趋势图当前使用的聚合粒度">当前桶：auto</span>
      <button class="btn ghost" id="clearBtn" type="button">重置筛选</button>
      <button class="btn ghost" id="advancedBtn" type="button" aria-expanded="false">高级筛选</button>
      <button class="btn ghost" id="autoRefreshBtn" type="button" aria-pressed="true">自动刷新：开</button>
      <button class="btn primary" id="refreshBtn" type="button">刷新</button>
    </div>
  </header>

  <section class="tabbar" aria-label="分析视图">
    <button class="tab active" data-tab="overview" type="button">总览</button>
    <button class="tab" data-tab="trends" type="button">趋势分析</button>
    <button class="tab" data-tab="models" type="button">模型分析</button>
    <button class="tab" data-tab="keys" type="button">客户端 Key 分析</button>
    <button class="tab" data-tab="credentials" type="button">凭证分析</button>
    <button class="tab" data-tab="heatmap" type="button">用量热力图</button>
    <button class="tab" data-tab="autoban" type="button">自动禁用</button>
  </section>

  <section class="panel filter-panel">
    <div class="filter-head">
      <div>
        <h2>筛选条件</h2>
        <p>筛选会联动 KPI、趋势、排行和最近请求。</p>
      </div>
      <div class="mini-meta" id="rangeLabel">最近 24 小时</div>
    </div>
    <div class="range-row" aria-label="时间范围">
      <button class="chip active" data-range="24h" type="button">最近 24 小时</button>
      <button class="chip" data-range="today" type="button">今天</button>
      <button class="chip" data-range="yesterday" type="button">昨天</button>
      <button class="chip" data-range="7d" type="button">最近 7 天</button>
      <button class="chip" data-range="30d" type="button">最近 30 天</button>
      <span class="spacer"></span>
      <button class="chip active" data-bucket="auto" type="button">自动</button>
      <button class="chip" data-bucket="hour" type="button">按小时</button>
      <button class="chip" data-bucket="day" type="button">按天</button>
    </div>
    <div class="filter-grid">
      <label class="field search-field"><span>搜索</span><input id="searchInput" placeholder="请求 ID、模型、Key ref、凭证、Provider、失败摘要"></label>
      <label class="field"><span>模型</span><select id="modelFilter"><option value="">全部模型</option></select></label>
      <label class="field"><span>客户端 Key</span><select id="keyFilter"><option value="">全部调用方密钥</option></select></label>
      <label class="field"><span>Provider</span><select id="providerFilter"><option value="">全部提供方</option></select></label>
      <label class="field"><span>凭证</span><select id="authFilter"><option value="">全部凭证</option></select></label>
      <label class="field"><span>状态</span><select id="statusFilter"><option value="all">全部状态</option><option value="success">成功</option><option value="failed">失败</option></select></label>
    </div>
    <div class="advanced-panel" id="advancedPanel" hidden>
      <label class="field"><span>凭证类型</span><select id="authTypeFilter"><option value="">全部凭证类型</option></select></label>
      <label class="field"><span>来源</span><select id="sourceFilter"><option value="">全部来源</option></select></label>
      <div class="advanced-note">高级筛选保持轻量，仅使用插件已脱敏落盘的维度。</div>
    </div>
    <div class="alert" id="errorPanel" hidden></div>
  </section>

  <section class="kpi-grid">
    <article class="kpi accent-blue"><span>请求数</span><strong id="requestsCard">0</strong><small id="requestsSub">当前范围内请求总数</small></article>
    <article class="kpi accent-green"><span>成功率</span><strong id="successCard">0%</strong><small id="latencySub">平均延迟 0ms</small></article>
    <article class="kpi accent-red"><span>失败数</span><strong id="failedCard">0</strong><small id="failureSub">失败率 0%</small></article>
    <article class="kpi accent-indigo"><span>总 Token</span><strong id="totalTokensCard">0</strong><small>输入 + 输出 + 推理</small></article>
    <article class="kpi accent-cyan"><span>输入 Token</span><strong id="inputTokensCard">0</strong><small id="inputSub">占比 0%</small></article>
    <article class="kpi accent-purple"><span>输出 Token</span><strong id="outputTokensCard">0</strong><small id="outputSub">占比 0%</small></article>
    <article class="kpi accent-slate"><span>缓存 Token</span><strong id="cacheTokensCard">0</strong><small id="cacheSub">缓存读写统计</small></article>
  </section>

  <main class="tab-panels">
    <section class="tab-panel active" data-panel="overview">
      <section class="panel chart-panel">
        <div class="panel-title"><div><h2>用量趋势总览</h2><p>请求、Token、失败和延迟在同一时间范围内联动展示。</p></div><div class="legend"><span><i class="blue"></i>请求</span><span><i class="cyan"></i>Token</span><span><i class="red"></i>失败</span></div></div>
        <div class="chart-grid two">
          <article class="chart-card"><h3>请求趋势</h3><svg id="requestChart" viewBox="0 0 720 260" role="img" aria-label="请求趋势"></svg></article>
          <article class="chart-card"><h3>Token 趋势</h3><svg id="tokenChart" viewBox="0 0 720 260" role="img" aria-label="Token 趋势"></svg></article>
        </div>
      </section>
      <section class="split">
        <article class="panel"><div class="panel-title"><h2>模型排行</h2><span class="mini-meta">Top 8</span></div><div id="modelRank" class="rank"></div></article>
        <article class="panel"><div class="panel-title"><h2>Provider 排行</h2><span class="mini-meta">Top 8</span></div><div id="providerRank" class="rank"></div></article>
      </section>
      <section class="panel">
        <div class="panel-title"><div><h2>Provider 概览</h2><p>对齐 CPAMP 的 provider overview，展示请求占比、成功率、Token 和平均延迟。</p></div></div>
        <div class="table-wrap"><table><thead><tr><th>Provider</th><th>请求数</th><th>请求占比</th><th>成功率</th><th>失败数</th><th>Token</th><th>平均延迟</th></tr></thead><tbody id="providerTableBody"></tbody></table></div>
      </section>
      <section class="panel">
        <div class="panel-title"><div><h2>最近请求</h2><p>仅显示最近 160 条脱敏请求摘要，不包含原始 Key 或敏感请求头。</p></div><span class="mini-meta" id="recentCount">0 条</span></div>
        <div class="table-wrap recent-table-wrap"><table><thead><tr><th>时间</th><th>Provider</th><th>模型</th><th>Key</th><th>凭证</th><th>状态</th><th>Token</th><th>延迟</th><th>失败摘要</th></tr></thead><tbody id="recentBody"></tbody></table></div>
      </section>
    </section>

    <section class="tab-panel" data-panel="trends">
      <section class="panel chart-panel">
        <div class="panel-title"><div><h2>趋势分析</h2><p>拆分请求量、成功/失败、Token 结构和延迟变化。</p></div></div>
        <div class="metric-chips" aria-label="趋势指标">
          <button class="metric-chip active" type="button">请求数</button>
          <button class="metric-chip" type="button">总 Token</button>
          <button class="metric-chip" type="button">成功率</button>
          <button class="metric-chip" type="button">平均延迟</button>
        </div>
        <div class="chart-grid two">
          <article class="chart-card"><h3>成功 / 失败</h3><svg id="healthChart" viewBox="0 0 720 260"></svg></article>
          <article class="chart-card"><h3>平均延迟</h3><svg id="latencyChart" viewBox="0 0 720 260"></svg></article>
          <article class="chart-card wide"><h3>Token 结构</h3><svg id="tokenBreakdownChart" viewBox="0 0 720 260"></svg></article>
        </div>
      </section>
    </section>

    <section class="tab-panel" data-panel="models">
      <section class="panel">
        <div class="panel-title"><div><h2>模型分析</h2><p>按模型聚合请求、失败率、Token 和平均延迟。</p></div></div>
        <div id="modelRankLarge" class="rank rank-large"></div>
        <div class="table-wrap"><table><thead><tr><th>模型</th><th>请求数</th><th>成功</th><th>失败</th><th>失败率</th><th>Token</th><th>平均延迟</th></tr></thead><tbody id="modelTableBody"></tbody></table></div>
      </section>
    </section>

    <section class="tab-panel" data-panel="keys">
      <section class="entity-layout">
        <section class="panel entity-main">
          <div class="panel-title"><div><h2>客户端 Key 分析</h2><p>只展示脱敏 Key ref，用于观察调用方分布。</p></div></div>
          <div id="keyRank" class="rank rank-large"></div>
          <div class="table-wrap"><table><thead><tr><th>Key ref</th><th>请求数</th><th>成功</th><th>失败</th><th>失败率</th><th>Token</th><th>平均延迟</th></tr></thead><tbody id="keyTableBody"></tbody></table></div>
        </section>
        <aside class="panel entity-side"><div class="panel-title"><h2>Key 摘要</h2></div><div id="keyInsights" class="insight-list"></div></aside>
      </section>
    </section>

    <section class="tab-panel" data-panel="credentials">
      <section class="entity-layout">
        <section class="panel entity-main">
          <div class="panel-title"><div><h2>凭证分析</h2><p>按 auth_index 或 auth ref 聚合请求表现。</p></div></div>
          <div id="authRank" class="rank rank-large"></div>
          <div class="table-wrap"><table><thead><tr><th>凭证</th><th>请求数</th><th>成功</th><th>失败</th><th>失败率</th><th>Token</th><th>平均延迟</th></tr></thead><tbody id="authTableBody"></tbody></table></div>
        </section>
        <aside class="panel entity-side"><div class="panel-title"><h2>凭证摘要</h2></div><div id="authInsights" class="insight-list"></div></aside>
      </section>
    </section>

    <section class="tab-panel" data-panel="heatmap">
      <section class="panel">
        <div class="panel-title"><div><h2>用量热力图</h2><p>星期 × 小时请求分布，帮助识别高峰时段。</p></div><span class="mini-meta">按本地时间显示</span></div>
        <div class="heatmap-toolbar"><span>指标：请求数</span><span>缩放：绝对值</span><span>数据源：后端聚合</span></div>
        <div id="heatmap" class="heatmap"></div>
      </section>
    </section>

    <section class="tab-panel" data-panel="autoban">
      <section class="panel">
        <div class="panel-title">
          <div><h2>自动禁用池</h2><p>429 按恢复头/兜底窗口定时恢复；401/402/403 永久禁用等待手动解禁。403 会豁免内容审查/安全拦截。</p></div>
          <div class="hero-actions"><span class="mini-meta" id="banCountMeta">0 条</span><button class="btn ghost" id="banRefreshBtn" type="button">刷新禁用池</button></div>
        </div>
        <div class="credential-row">
          <label class="field"><span>CPA 面板密码 / Management Key</span><input id="managementKeyInput" type="password" autocomplete="off" placeholder="仅缓存在插件进程内存，不写入配置或磁盘"></label>
          <button class="btn ghost" id="saveManagementKeyBtn" type="button">缓存密码并重试同步</button>
          <span class="mini-meta" id="managementKeyMeta">未缓存</span>
        </div>
        <div class="ban-summary" id="banSummary"></div>
        <div class="table-wrap ban-table-wrap"><table><thead><tr><th>Provider</th><th>Auth ID</th><th>分类</th><th>状态码</th><th>同步</th><th>恢复时间</th><th>剩余</th><th>最近错误</th><th>操作</th></tr></thead><tbody id="banTableBody"></tbody></table></div>
      </section>
    </section>
  </main>
</div>
<script>
`

const uiDocTail = `
boot();
</script>
</body>
</html>
`
