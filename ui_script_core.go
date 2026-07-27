package main

const uiScriptCore = `
  const state = {range:'24h', bucket:'auto', tab:'overview', autoRefresh:true, timer:null, data:{status:null, overview:null, trends:null, filters:null, models:[], providers:[], keys:[], auths:[], recent:[], providerOverview:null, credentials:null, alerts:null, heatmap:null}};
  const $ = id => document.getElementById(id);
  const fmt = new Intl.NumberFormat('zh-CN');
  function shortNum(n){ n=Number(n||0); if(n>=1e9)return (n/1e9).toFixed(1)+'B'; if(n>=1e6)return (n/1e6).toFixed(1)+'M'; if(n>=1e3)return (n/1e3).toFixed(1)+'K'; return fmt.format(Math.round(n)); }
  function pct(v){ return ((Number(v||0))*100).toFixed(1)+'%'; }
  function ms(v){ v=Number(v||0); return v>=1000?(v/1000).toFixed(1)+'s':Math.round(v)+'ms'; }
  function esc(s){ return String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c])); }
  function safeArray(v){ return Array.isArray(v) ? v : []; }
  function errorMessage(e){ if(!e)return '未知错误'; if(typeof e==='string')return e; if(e.message)return e.message; try{return JSON.stringify(e);}catch(_){return String(e);} }
  function showError(msg){ const el=$('errorPanel'); if(!msg){ el.hidden=true; el.textContent=''; return; } el.hidden=false; el.textContent=msg; }
  function setHealth(kind,text){ const dot=$('healthDot'); dot.className='status-dot '+(kind||''); $('healthText').textContent=text||''; }
  async function api(path){
    let r, text;
    try{ r=await fetch(BASE+path,{headers:{'Accept':'application/json'},credentials:'same-origin'}); }
    catch(e){ throw new Error('网络请求失败：'+errorMessage(e)); }
    try{ text=await r.text(); }catch(e){ throw new Error('读取响应失败：'+errorMessage(e)); }
    const ct=(r.headers.get('content-type')||'').toLowerCase();
    let j=null;
    if(text){
      if(ct.indexOf('json')<0 && text.trim().charAt(0)!=='{' && text.trim().charAt(0)!=='['){
        throw new Error('接口返回非 JSON，HTTP '+r.status);
      }
      try{ j=JSON.parse(text); }catch(e){ throw new Error('解析接口响应失败，HTTP '+r.status); }
    }else{
      j={};
    }
    if(!r.ok || (j && j.ok===false)){
      const detail = j && (j.error || (j.message));
      throw new Error((typeof detail==='string' && detail) ? detail : ('HTTP '+r.status));
    }
    return j;
  }
  function carryPageAuthParams(p){
    try{
      if(typeof location==='undefined' || !location.search)return p;
      const cur=new URLSearchParams(location.search);
      ['key','management_key','managementKey','secret_key','secretKey','access_token'].forEach(k=>{ const v=cur.get(k); if(v && !p.has(k))p.set(k,v); });
    }catch(_){ }
    return p;
  }
  function params(extra={}){
    const p=new URLSearchParams();
    p.set('range',state.range);
    p.set('bucket',state.bucket);
    const q=$('searchInput').value.trim();
    if(q)p.set('q',q);
    for(const pair of [['modelFilter','model'],['keyFilter','api_key'],['providerFilter','provider'],['authFilter','auth'],['authTypeFilter','auth_type'],['sourceFilter','source'],['statusFilter','status']]){
      const el=$(pair[0]); const v=el?el.value:''; if(v && v!=='all')p.set(pair[1],v);
    }
    for(const k in extra){ const v=extra[k]; if(v!==undefined&&v!==null&&v!=='')p.set(k,v); }
    carryPageAuthParams(p);
    return '?'+p.toString();
  }
  async function fetchAll(){
    const tzOffset=String(-new Date().getTimezoneOffset());
    const calls = {
      status: api('/status'),
      overview: api('/overview'+params()),
      trends: api('/trends'+params()),
      filters: api('/filters'+params()),
      models: api('/dimensions'+params({dimension:'model',limit:12})),
      providers: api('/dimensions'+params({dimension:'provider',limit:12})),
      keys: api('/dimensions'+params({dimension:'api_key',limit:12})),
      auths: api('/dimensions'+params({dimension:'auth',limit:12})),
      recent: api('/recent'+params({limit:160})),
      providerOverview: api('/providers'+params({limit:20})),
      credentials: api('/credentials'+params({kind:'all',limit:50})),
      alerts: api('/alerts'+params({min_requests:5})),
      heatmap: api('/heatmap'+params({bucket:'hour_of_week',tz_offset_min:tzOffset}))
    };
    const entries=Object.entries(calls);
    const settled=await Promise.allSettled(entries.map(x=>x[1]));
    const errors=[];
    settled.forEach((res,i)=>{
      const key=entries[i][0];
      if(res.status==='fulfilled'){
        const v=res.value;
        if(key==='models'||key==='providers'||key==='keys'||key==='auths') state.data[key]=safeArray(v.items);
        else if(key==='recent') state.data.recent=safeArray(v.items);
        else state.data[key]=v;
      }else{
        errors.push(key+'：'+errorMessage(res.reason));
      }
    });
    return errors;
  }
  async function refresh(){
    $('refreshBtn').disabled=true;
    setHealth('warn','正在刷新数据');
    try{
      const errors=await fetchAll();
      renderAll();
      if(errors.length){ showError('部分数据加载失败：'+errors.slice(0,3).join('；')); setHealth('warn','部分数据不可用'); }
      else { showError(''); setHealth('ok','插件运行正常'); }
      $('lastUpdated').textContent='最后刷新：'+new Date().toLocaleTimeString();
    }catch(e){
      showError('加载失败：'+errorMessage(e));
      setHealth('bad','无法读取用量数据');
    }finally{
      $('refreshBtn').disabled=false;
    }
  }
  function renderAll(){
    renderStatus(state.data.status||{});
    renderOverview((state.data.overview&&state.data.overview.summary)||{});
    renderFilters((state.data.filters&&state.data.filters.filters)||{});
    const series=safeArray(state.data.trends&&state.data.trends.series);
    renderCharts(series);
    renderDimensionViews();
    renderRecent(safeArray(state.data.recent));
    renderHeatmap(state.data.heatmap||{}, series);
    const bucket=(state.data.trends&&state.data.trends.bucket)||state.bucket||'auto';
    $('bucketLabel').textContent='当前桶：'+bucket;
    $('rangeLabel').textContent=rangeText(state.range);
  }
  function renderStatus(s){
    const dropped=Number(s.dropped_usage_records||0);
    const accepted=Number(s.accepted_usage_records||0);
    if(dropped>0){ showError('已有 '+shortNum(dropped)+' 条分析记录因队列满被丢弃；CPA 请求未受影响。'); }
    $('requestsSub').textContent='已接收 '+shortNum(accepted)+' 条用量记录';
  }
  function renderOverview(s){
    $('requestsCard').textContent=shortNum(s.requests);
    $('successCard').textContent=pct(s.success_rate);
    $('failedCard').textContent=shortNum(s.failed);
    $('totalTokensCard').textContent=shortNum(s.total_tokens);
    $('inputTokensCard').textContent=shortNum(s.input_tokens);
    $('outputTokensCard').textContent=shortNum(s.output_tokens);
    const cacheTotal=Number(s.cached_tokens||0)+Number(s.cache_read_tokens||0)+Number(s.cache_creation_tokens||0);
    $('cacheTokensCard').textContent=shortNum(cacheTotal);
    $('latencySub').textContent='平均延迟 '+ms(s.avg_latency_ms);
    $('failureSub').textContent='失败率 '+pct(s.failure_rate);
    const total=Number(s.total_tokens||0)||1;
    $('inputSub').textContent='占比 '+pct(Number(s.input_tokens||0)/total);
    $('outputSub').textContent='占比 '+pct(Number(s.output_tokens||0)/total);
    $('cacheSub').textContent='读 '+shortNum(s.cache_read_tokens)+' / 写 '+shortNum(s.cache_creation_tokens);
    $('costCard').textContent='—';
    $('costSub').textContent='价格表未启用';
  }
  function renderFilters(f){
    fillSelect('modelFilter',safeArray(f.models),'全部模型');
    fillSelect('keyFilter',safeArray(f.api_keys),'全部调用方密钥');
    fillSelect('providerFilter',safeArray(f.providers),'全部提供方');
    fillSelect('authFilter',safeArray(f.auths),'全部凭证');
    fillSelect('authTypeFilter',safeArray(f.auth_types),'全部凭证类型');
    fillSelect('sourceFilter',safeArray(f.sources),'全部来源');
  }
  function fillSelect(id,items,label){ const el=$(id), old=el.value; const normalized=items.filter(v=>v!==undefined&&v!==null&&String(v).trim()!=='').map(String); el.innerHTML='<option value="">'+label+'</option>'+normalized.map(v=>'<option value="'+esc(v)+'">'+esc(v)+'</option>').join(''); if(normalized.includes(old))el.value=old; }
  function renderDimensionViews(){
    const providerItems=safeArray(state.data.providerOverview&&state.data.providerOverview.providers).length?safeArray(state.data.providerOverview.providers):state.data.providers||[];
    const credentialItems=safeArray(state.data.credentials&&state.data.credentials.items);
    const keyItems=credentialItems.filter(it=>it.kind==='api_key');
    const authItems=credentialItems.filter(it=>it.kind==='auth');
    const keys=keyItems.length?keyItems:(state.data.keys||[]);
    const auths=authItems.length?authItems:(state.data.auths||[]);
    renderRank('modelRank',state.data.models||[]);
    renderRank('providerRank',providerItems);
    renderRank('modelRankLarge',state.data.models||[]);
    renderRank('keyRank',keys);
    renderRank('authRank',auths);
    renderDimensionTable('modelTableBody',state.data.models||[],'模型');
    renderDimensionTable('keyTableBody',keys,'Key ref');
    renderDimensionTable('authTableBody',auths,'凭证');
    renderProviderTable(providerItems);
    renderEntityInsights('keyInsights',keys,'Key');
    renderEntityInsights('authInsights',auths,'凭证');
    renderAnomalies();
  }
  function renderProviderTable(items){
    const body=$('providerTableBody'); if(!body)return;
    items=safeArray(items);
    if(!items.length){ body.innerHTML='<tr><td colspan="7" class="empty">暂无 Provider 数据</td></tr>'; return; }
    const total=items.reduce((n,it)=>n+Number(it.requests||0),0)||1;
    body.innerHTML=items.map(it=>'<tr><td>'+esc(it.label||it.provider||it.key||'未标记')+'</td><td>'+shortNum(it.requests||0)+'</td><td>'+pct(Number(it.requests||0)/total)+'</td><td>'+pct(Number(it.success_rate!==undefined?it.success_rate:(1-Number(it.failure_rate||0))))+'</td><td>'+shortNum(it.failed||0)+'</td><td>'+shortNum(it.total_tokens||0)+'</td><td>'+ms(it.avg_latency_ms||0)+'</td></tr>').join('');
  }
  function renderEntityInsights(id,items,label){
    const el=$(id); if(!el)return;
    items=safeArray(items);
    if(!items.length){ el.innerHTML='<div class="insight-card"><span>'+esc(label)+' 数量</span><strong>0</strong><small>当前筛选范围内暂无数据。</small></div>'; return; }
    const totalReq=items.reduce((n,it)=>n+Number(it.requests||0),0);
    const top=items[0]||{};
    const risky=items.filter(it=>Number(it.failure_rate||0)>=0.03 || Number(it.failed||0)>0);
    el.innerHTML='<div class="insight-card"><span>活跃 '+esc(label)+'</span><strong>'+shortNum(items.length)+'</strong><small>当前筛选范围内出现过请求的实体数量。</small></div>'+
      '<div class="insight-card"><span>主要贡献者</span><strong class="mono">'+esc(top.label||top.ref||top.key||'—')+'</strong><small>'+shortNum(top.requests||0)+' 次请求，占 '+pct(Number(top.requests||0)/(totalReq||1))+'。</small></div>'+
      '<div class="insight-card '+(risky.length?'warn':'')+'"><span>异常关注</span><strong>'+shortNum(risky.length)+'</strong><small>存在失败或失败率超过 3% 的实体。</small></div>';
  }
  function renderAnomalies(){
    const el=$('anomalyList'); if(!el)return;
    const alerts=safeArray(state.data.alerts&&state.data.alerts.alerts);
    if(alerts.length){ el.innerHTML=alerts.slice(0,5).map(it=>'<div class="insight-card '+(it.severity==='critical'?'bad':'warn')+'"><span>'+esc(it.title||it.type||'异常提示')+'</span><strong>'+esc(it.key||'—')+'</strong><small>'+esc(it.message||'当前范围存在异常，需要关注。')+'</small></div>').join(''); return; }
    const all=[].concat(state.data.models||[],state.data.providers||[],state.data.keys||[],state.data.auths||[]);
    const risky=all.filter(it=>Number(it.requests||0)>=5 && (Number(it.failure_rate||0)>=0.05 || Number(it.failed||0)>=3)).slice(0,5);
    if(!risky.length){ el.innerHTML='<div class="insight-card"><span>暂无明显异常</span><strong>稳定</strong><small>当前范围内没有发现高失败率实体。</small></div>'; return; }
    el.innerHTML=risky.map(it=>'<div class="insight-card bad"><span>'+esc(it.label||it.key||'未标记')+'</span><strong>失败率 '+pct(it.failure_rate||0)+'</strong><small>'+shortNum(it.requests||0)+' 次请求，失败 '+shortNum(it.failed||0)+' 次。</small></div>').join('');
  }
  function switchTab(tab){ state.tab=tab; document.querySelectorAll('[data-tab]').forEach(b=>b.classList.toggle('active',b.dataset.tab===tab)); document.querySelectorAll('[data-panel]').forEach(p=>p.classList.toggle('active',p.dataset.panel===tab)); }
  function rangeText(v){ return ({'24h':'最近 24 小时','today':'今天','yesterday':'昨天','7d':'最近 7 天','30d':'最近 30 天'})[v] || '最近 24 小时'; }
  function debounce(fn,delay){ let t=null; return function(){ clearTimeout(t); t=setTimeout(fn,delay); }; }
  function setAutoRefresh(on){
    state.autoRefresh=!!on;
    if(state.timer){ clearInterval(state.timer); state.timer=null; }
    if(state.autoRefresh){ state.timer=setInterval(refresh,30000); }
    const btn=$('autoRefreshBtn');
    if(btn){ btn.textContent='自动刷新：'+(state.autoRefresh?'开':'关'); btn.setAttribute('aria-pressed',state.autoRefresh?'true':'false'); btn.classList.toggle('active',state.autoRefresh); }
  }
  function setAdvanced(open){
    const panel=$('advancedPanel'), btn=$('advancedBtn');
    if(!panel || !btn)return;
    panel.hidden=!open;
    panel.style.display=open?'grid':'none';
    btn.setAttribute('aria-expanded',open?'true':'false');
    btn.textContent=open?'收起高级':'高级筛选';
  }
  function setChipGroup(selector,attr,value){
    document.querySelectorAll(selector).forEach(b=>b.classList.toggle('active',b.dataset[attr]===value));
  }
  function resetFilters(){
    $('searchInput').value='';
    state.range='24h';
    state.bucket='auto';
    setChipGroup('[data-range]','range',state.range);
    setChipGroup('[data-bucket]','bucket',state.bucket);
    ['modelFilter','keyFilter','providerFilter','authFilter','authTypeFilter','sourceFilter'].forEach(id=>{ const el=$(id); if(el)el.value=''; });
    const status=$('statusFilter'); if(status)status.value='all';
    setAdvanced(false);
    refresh();
  }
  function bind(){
    document.querySelectorAll('[data-tab]').forEach(b=>b.onclick=()=>switchTab(b.dataset.tab));
    document.querySelectorAll('[data-range]').forEach(b=>b.onclick=()=>{document.querySelectorAll('[data-range]').forEach(x=>x.classList.remove('active')); b.classList.add('active'); state.range=b.dataset.range; refresh();});
    document.querySelectorAll('[data-bucket]').forEach(b=>b.onclick=()=>{document.querySelectorAll('[data-bucket]').forEach(x=>x.classList.remove('active')); b.classList.add('active'); state.bucket=b.dataset.bucket; refresh();});
    ['modelFilter','keyFilter','providerFilter','authFilter','authTypeFilter','sourceFilter','statusFilter'].forEach(id=>{ const el=$(id); if(el)el.addEventListener('change',refresh); });
    $('searchInput').addEventListener('input',debounce(refresh,350));
    $('searchInput').addEventListener('keydown',e=>{if(e.key==='Enter')refresh();});
    $('refreshBtn').onclick=refresh;
    $('autoRefreshBtn').onclick=()=>setAutoRefresh(!state.autoRefresh);
    $('advancedBtn').onclick=()=>setAdvanced($('advancedPanel').hidden);
    $('clearBtn').onclick=resetFilters;
  }
  function boot(){ bind(); setAdvanced(false); setAutoRefresh(true); refresh(); }
`
