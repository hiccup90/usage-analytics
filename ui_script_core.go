package main

const uiScriptCore = `
  const state = {range:'24h', bucket:'auto', tab:'overview', autoRefresh:true, timer:null, failStreak:0, inFlight:false, managementKey:'', data:{status:null, overview:null, trends:null, filters:null, models:[], providers:[], keys:[], auths:[], recent:[], providerOverview:null, credentials:null, heatmap:null, bans:null}};
  const $ = id => document.getElementById(id);
  const fmt = new Intl.NumberFormat('zh-CN');
  function shortNum(n){ n=Number(n||0); if(n>=1e9)return (n/1e9).toFixed(1)+'B'; if(n>=1e6)return (n/1e6).toFixed(1)+'M'; if(n>=1e3)return (n/1e3).toFixed(1)+'K'; return fmt.format(Math.round(n)); }
  function pct(v){ return ((Number(v||0))*100).toFixed(1)+'%'; }
  function ms(v){ v=Number(v||0); return v>=1000?(v/1000).toFixed(1)+'s':Math.round(v)+'ms'; }
  function banDuration(seconds){
    seconds=Number(seconds||0);
    if(seconds<=0)return '待恢复';
    const hours=seconds/3600;
    if(hours>=24)return (hours/24).toFixed(1)+' 天';
    if(hours>=1)return (Math.ceil(hours*10)/10).toFixed(1)+' 小时';
    if(seconds>=60)return Math.ceil(seconds/60)+' 分钟';
    return Math.ceil(seconds)+' 秒';
  }
  function banCategoryLabel(category){
    return ({quota:'限流/额度',unauthorized:'凭证失效',spending_limit:'账单/消费上限',permission:'权限/封禁',manual:'手动禁用',other:'其他'})[category]||category||'其他';
  }
  function banRemainingSeconds(item){
    const deadline=Date.parse(item&&item.reset_at||'');
    if(Number.isFinite(deadline))return Math.max(0,(deadline-Date.now())/1000);
    return Number(item&&item.remaining_seconds||0);
  }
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
  async function apiPost(path, body){
    const p=new URLSearchParams(); carryPageAuthParams(p);
    const qs=p.toString();
    const headers={'Accept':'application/json','Content-Type':'application/json'};
    if(state.managementKey)headers['Author'+'ization']='Bearer '+state.managementKey;
    let r, text;
    try{ r=await fetch(MGMT+path+(qs?'?'+qs:''),{method:'POST',headers:headers,credentials:'same-origin',body:JSON.stringify(body||{})}); }
    catch(e){ throw new Error('网络请求失败：'+errorMessage(e)); }
    try{ text=await r.text(); }catch(e){ throw new Error('读取响应失败：'+errorMessage(e)); }
    let j={}; if(text){ try{ j=JSON.parse(text); }catch(e){ throw new Error('解析接口响应失败，HTTP '+r.status); } }
    if(!r.ok || (j && j.ok===false)){ throw new Error((j && (j.error||j.message)) || ('HTTP '+r.status)); }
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
  function storeResult(key,v){
    if(key==='models'||key==='providers'||key==='keys'||key==='auths') state.data[key]=safeArray(v.items);
    else if(key==='recent') state.data.recent=safeArray(v.items);
    else if(key==='bansSummary') state.data.bans=Object.assign({},state.data.bans||{},v||{});
    else if(key==='bansList') state.data.bans=Object.assign({},state.data.bans||{},v||{});
    else state.data[key]=v;
  }
  async function runCalls(calls){
    const entries=Object.entries(calls);
    const settled=await Promise.allSettled(entries.map(x=>x[1]));
    const errors=[];
    settled.forEach((res,i)=>{
      const key=entries[i][0];
      if(res.status==='fulfilled') storeResult(key,res.value);
      else errors.push(key+'：'+errorMessage(res.reason));
    });
    return errors;
  }
  function activeTabCalls(){
    const tab=state.tab||'overview';
    if(tab==='overview'){
      return {
        trends: api('/trends'+params()),
        models: api('/dimensions'+params({dimension:'model',limit:12})),
        providers: api('/dimensions'+params({dimension:'provider',limit:12})),
        recent: api('/recent'+params({limit:160})),
        providerOverview: api('/providers'+params({limit:20}))
      };
    }
    if(tab==='trends') return {trends: api('/trends'+params())};
    if(tab==='models') return {models: api('/dimensions'+params({dimension:'model',limit:50}))};
    if(tab==='keys') return {keys: api('/dimensions'+params({dimension:'api_key',limit:50}))};
    if(tab==='credentials') return {auths: api('/dimensions'+params({dimension:'auth',limit:50}))};
    if(tab==='heatmap'){
      const tzOffset=String(-new Date().getTimezoneOffset());
      return {heatmap: api('/heatmap'+params({bucket:'hour_of_week',tz_offset_min:tzOffset}))};
    }
    if(tab==='autoban') return {bansSummary: api('/bans/summary'), bansList: api('/bans/list?limit=200')};
    return {};
  }
  async function fetchCurrentTab(){
    const calls=Object.assign({
      status: api('/status'),
      overview: api('/overview'+params()),
      filters: api('/filters'+params())
    },activeTabCalls());
    return runCalls(calls);
  }
  async function refresh(){
    // Drop overlapping refreshes: filter changes, tab switches and the auto timer
    // can otherwise stack concurrent fan-outs over the same aggregation path.
    if(state.inFlight)return;
    state.inFlight=true;
    $('refreshBtn').disabled=true;
    setHealth('warn','正在刷新数据');
    try{
      const errors=await fetchCurrentTab();
      renderAll();
      if(errors.length){ showError('部分数据加载失败：'+errors.slice(0,3).join('；')); setHealth('warn','部分数据不可用'); state.failStreak++; }
      else { showError(''); setHealth('ok','插件运行正常'); state.failStreak=0; }
      $('lastUpdated').textContent='最后刷新：'+new Date().toLocaleTimeString();
    }catch(e){
      showError('加载失败：'+errorMessage(e));
      setHealth('bad','无法读取用量数据');
      state.failStreak++;
    }finally{
      state.inFlight=false;
      $('refreshBtn').disabled=false;
      scheduleAutoRefresh();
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
    renderBans(state.data.bans||{});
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
  function renderBans(data){
    data=data||{};
    const bans=safeArray(data.bans);
    const meta=$('banCountMeta'); if(meta) meta.textContent=shortNum(data.count||bans.length)+' 条';
    const keyMeta=$('managementKeyMeta'); if(keyMeta) keyMeta.textContent=data.management_credential_cached?'密码已缓存':'未缓存密码';
    const summary=$('banSummary');
    if(summary){
      summary.innerHTML=[
        ['quota_count','429 定时恢复'],['unauthorized_count','401 永久'],['spending_limit_count','402 永久'],['permission_count','403 永久'],['pending_restore','待恢复'],['unsynced_count','待同步']
      ].map(x=>'<div class="summary-chip"><span>'+esc(x[1])+'</span><strong>'+shortNum(data[x[0]]||0)+'</strong></div>').join('');
    }
    const body=$('banTableBody'); if(!body)return;
    if(!bans.length){ body.innerHTML='<tr><td colspan="9" class="empty">暂无自动禁用记录</td></tr>'; return; }
    body.innerHTML=bans.map(it=>{
      const sync=it.cpa_synced?'<span class="badge badge-ok">已同步</span>':'<span class="badge badge-fail">待同步</span>';
      const remain=it.reset_source==='manual_unban'?'手动解禁':banDuration(banRemainingSeconds(it));
      const reset=it.reset_at?new Date(it.reset_at).toLocaleString():'—';
      const canUnban=it.ban_id && !it.pending_restore;
      const label=it.auth_ref||it.auth_id||'';
      return '<tr><td>'+esc(it.provider||'')+'</td><td class="mono">'+esc(label)+'</td><td>'+esc(banCategoryLabel(it.category))+'</td><td>'+esc(it.status_code||'')+'</td><td>'+sync+'</td><td>'+esc(reset)+'</td><td>'+esc(remain)+'</td><td title="'+esc(it.cpa_sync_error||'')+'">'+esc((it.cpa_sync_error||'').slice(0,80))+'</td><td>'+(canUnban?'<button class="btn ghost small" data-unban="'+esc(it.ban_id)+'" data-label="'+esc(label)+'" type="button">手动解禁</button>':'—')+'</td></tr>';
    }).join('');
    body.querySelectorAll('[data-unban]').forEach(btn=>{ btn.onclick=()=>unbanAuth(btn.dataset.unban, btn.dataset.label); });
  }
  async function unbanAuth(banID,label){
    if(!banID)return;
    if(!confirm('确认手动解禁 '+(label||banID)+'？'))return;
    try{
      await apiPost('/bans/unban',{ban_id:banID});
      await refresh();
    }catch(e){ showError('手动解禁失败：'+errorMessage(e)); }
  }
  async function saveManagementKey(){
    const input=$('managementKeyInput');
    const key=input?input.value.trim():'';
    if(!key){ showError('请先填写 CPA 面板密码 / Management Key'); return; }
    const btn=$('saveManagementKeyBtn'); if(btn)btn.disabled=true;
    try{
      state.managementKey=key;
      const resp=await apiPost('/bans/credential',{management_key:key});
      if(input)input.value='';
      showError('');
      await refresh();
      const meta=$('managementKeyMeta'); if(meta)meta.textContent='密码已缓存，已重试 '+shortNum(resp.queued_unsynced||0)+' 条待同步';
    }catch(e){ state.managementKey=''; showError('缓存 CPA 面板密码失败：'+errorMessage(e)); }
    finally{ if(btn)btn.disabled=false; }
  }
  function switchTab(tab){ state.tab=tab; document.querySelectorAll('[data-tab]').forEach(b=>b.classList.toggle('active',b.dataset.tab===tab)); document.querySelectorAll('[data-panel]').forEach(p=>p.classList.toggle('active',p.dataset.panel===tab)); refresh(); }
  function rangeText(v){ return ({'24h':'最近 24 小时','today':'今天','yesterday':'昨天','7d':'最近 7 天','30d':'最近 30 天'})[v] || '最近 24 小时'; }
  function debounce(fn,delay){ let t=null; return function(){ clearTimeout(t); t=setTimeout(fn,delay); }; }
  function autoRefreshDelay(){
    // 失败时指数退避，最多 8 倍（4 分钟），避免后端不可用时前端持续打点。
    const factor=Math.min(8,Math.pow(2,state.failStreak||0));
    return 30000*factor;
  }
  function scheduleAutoRefresh(){
    if(state.timer){ clearTimeout(state.timer); state.timer=null; }
    if(!state.autoRefresh)return;
    if(typeof document!=='undefined' && document.hidden)return;
    state.timer=setTimeout(async()=>{ state.timer=null; await refresh(); scheduleAutoRefresh(); },autoRefreshDelay());
  }
  function setAutoRefresh(on){
    state.autoRefresh=!!on;
    scheduleAutoRefresh();
    const btn=$('autoRefreshBtn');
    if(btn){ btn.textContent='自动刷新：'+(state.autoRefresh?'开':'关'); btn.setAttribute('aria-pressed',state.autoRefresh?'true':'false'); btn.classList.toggle('active',state.autoRefresh); }
  }
  function bindVisibility(){
    if(typeof document==='undefined' || !document.addEventListener)return;
    // 页面不可见时不再定时打接口；重新可见时立刻补一次并恢复定时。
    document.addEventListener('visibilitychange',()=>{
      if(document.hidden){ if(state.timer){ clearTimeout(state.timer); state.timer=null; } return; }
      if(!state.autoRefresh)return;
      refresh().then(scheduleAutoRefresh);
    });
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
    const br=$('banRefreshBtn'); if(br)br.onclick=refresh;
    const mk=$('saveManagementKeyBtn'); if(mk)mk.onclick=saveManagementKey;
    const mi=$('managementKeyInput'); if(mi)mi.addEventListener('keydown',e=>{if(e.key==='Enter')saveManagementKey();});
  }
  function boot(){ bind(); bindVisibility(); setAdvanced(false); setAutoRefresh(true); refresh(); }
`
