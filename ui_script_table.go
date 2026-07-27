package main

const uiScriptTable = `
  function renderRecent(items){
    items=safeArray(items);
    const body=$('recentBody'); if(!body)return;
    $('recentCount').textContent=shortNum(items.length)+' 条';
    if(!items.length){ body.innerHTML='<tr><td colspan="9" class="empty">暂无请求记录</td></tr>'; return; }
    body.innerHTML=items.map(it=>{
      const t=new Date(it.requested_at);
      const status=it.failed ? ('失败 '+(it.status_code||'')) : '成功';
      const cls=it.failed ? 'badge badge-fail' : 'badge badge-ok';
      const auth=it.auth_index || it.auth_ref || '';
      const fail=it.failure_class || it.failure_preview || '';
      return '<tr><td>'+esc(isNaN(t)?'':t.toLocaleString())+'</td><td>'+esc(it.provider||'')+'</td><td>'+esc(it.model||it.alias||'')+'</td><td class="mono">'+esc(it.api_key_ref||'')+'</td><td class="mono">'+esc(auth)+'</td><td><span class="'+cls+'">'+esc(status)+'</span></td><td>'+shortNum(it.total_tokens||0)+'</td><td>'+ms(it.latency_ms||0)+'</td><td title="'+esc(it.failure_preview||'')+'">'+esc(fail)+'</td></tr>';
    }).join('');
  }
  function renderDimensionTable(id,items,emptyLabel){
    const body=$(id); if(!body)return;
    items=safeArray(items);
    if(!items.length){ body.innerHTML='<tr><td colspan="7" class="empty">暂无'+esc(emptyLabel||'维度')+'数据</td></tr>'; return; }
    body.innerHTML=items.map(it=>{
      const label=it.label||it.key||'未标记';
      return '<tr><td class="mono">'+esc(label)+'</td><td>'+shortNum(it.requests||0)+'</td><td>'+shortNum(it.success||0)+'</td><td>'+shortNum(it.failed||0)+'</td><td>'+pct(it.failure_rate||0)+'</td><td>'+shortNum(it.total_tokens||0)+'</td><td>'+ms(it.avg_latency_ms||0)+'</td></tr>';
    }).join('');
  }
`
