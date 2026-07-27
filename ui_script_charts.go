package main

const uiScriptCharts = `
  function renderCharts(series){
    series=safeArray(series);
    drawLineChart('requestChart',[{name:'请求',color:'#2563eb',values:series.map(p=>({t:p.ts,v:p.requests||0}))},{name:'失败',color:'#ef4444',values:series.map(p=>({t:p.ts,v:p.failed||0}))}],{unit:'次'});
    drawLineChart('tokenChart',[{name:'总 Token',color:'#06b6d4',values:series.map(p=>({t:p.ts,v:p.total_tokens||0}))},{name:'输入',color:'#6366f1',values:series.map(p=>({t:p.ts,v:p.input_tokens||0}))},{name:'输出',color:'#8b5cf6',values:series.map(p=>({t:p.ts,v:p.output_tokens||0}))}],{unit:'Token'});
    drawLineChart('healthChart',[{name:'成功',color:'#10b981',values:series.map(p=>({t:p.ts,v:p.success||0}))},{name:'失败',color:'#ef4444',values:series.map(p=>({t:p.ts,v:p.failed||0}))}],{unit:'次'});
    drawLineChart('latencyChart',[{name:'平均延迟',color:'#f59e0b',values:series.map(p=>({t:p.ts,v:p.avg_latency_ms||0}))},{name:'平均 TTFT',color:'#2563eb',values:series.map(p=>({t:p.ts,v:p.avg_ttft_ms||0}))}],{unit:'ms'});
    drawLineChart('tokenBreakdownChart',[{name:'输入',color:'#2563eb',values:series.map(p=>({t:p.ts,v:p.input_tokens||0}))},{name:'输出',color:'#06b6d4',values:series.map(p=>({t:p.ts,v:p.output_tokens||0}))},{name:'缓存',color:'#10b981',values:series.map(p=>({t:p.ts,v:(Number(p.cached_tokens||0)+Number(p.cache_read_tokens||0)+Number(p.cache_creation_tokens||0))}))},{name:'推理',color:'#8b5cf6',values:series.map(p=>({t:p.ts,v:p.reasoning_tokens||0}))}],{unit:'Token'});
  }
  function drawLineChart(id,series,opts){
    const svg=$(id); if(!svg)return;
    const W=720,H=260,PX=38,PY=28;
    svg.innerHTML='';
    series=(series||[]).filter(s=>safeArray(s.values).length);
    if(!series.length){ drawSvgEmpty(svg,W,H,'暂无数据'); return; }
    const count=Math.max(...series.map(s=>s.values.length));
    const all=[]; series.forEach(s=>s.values.forEach(p=>all.push(Number(p.v||0))));
    const max=Math.max(1,...all);
    const step=count>1 ? (W-PX*2)/(count-1) : 0;
    for(let i=0;i<5;i++){
      const y=PY+i*(H-PY*2)/4;
      svg.insertAdjacentHTML('beforeend','<line class="grid-line" x1="'+PX+'" y1="'+y.toFixed(1)+'" x2="'+(W-PX)+'" y2="'+y.toFixed(1)+'"></line>');
    }
    svg.insertAdjacentHTML('beforeend','<line class="axis-line" x1="'+PX+'" y1="'+(H-PY)+'" x2="'+(W-PX)+'" y2="'+(H-PY)+'"></line>');
    svg.insertAdjacentHTML('beforeend','<text x="'+PX+'" y="18" fill="#667085" font-size="12">峰值 '+shortNum(max)+(opts&&opts.unit?' '+opts.unit:'')+'</text>');
    series.forEach((s,si)=>{
      const pts=s.values.map((p,i)=>[PX+i*step,H-PY-(Number(p.v||0)/max)*(H-PY*2),p]);
      const d=pts.map((p,i)=>(i?'L':'M')+p[0].toFixed(1)+' '+p[1].toFixed(1)).join(' ');
      if(si===0 && pts.length){
        const area=d+' L '+pts[pts.length-1][0].toFixed(1)+' '+(H-PY)+' L '+PX+' '+(H-PY)+' Z';
        svg.insertAdjacentHTML('beforeend','<path d="'+area+'" fill="'+s.color+'14"></path>');
      }
      svg.insertAdjacentHTML('beforeend','<path d="'+d+'" fill="none" stroke="'+s.color+'" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"></path>');
      pts.forEach(p=>svg.insertAdjacentHTML('beforeend','<circle cx="'+p[0].toFixed(1)+'" cy="'+p[1].toFixed(1)+'" r="3.5" fill="'+s.color+'"><title>'+esc(s.name)+' '+new Date(p[2].t).toLocaleString()+'：'+shortNum(p[2].v)+'</title></circle>'));
    });
    drawLegend(svg,series,W,PY);
  }
  function drawLegend(svg,series,W,PY){
    let x=W-14;
    for(let i=series.length-1;i>=0;i--){
      const name=String(series[i].name||'');
      const w=Math.max(48,name.length*13+22);
      x-=w;
      svg.insertAdjacentHTML('beforeend','<circle cx="'+x+'" cy="17" r="4" fill="'+series[i].color+'"></circle><text x="'+(x+8)+'" y="21" fill="#667085" font-size="12">'+esc(name)+'</text>');
    }
  }
  function drawSvgEmpty(svg,W,H,msg){ svg.innerHTML='<text x="'+(W/2)+'" y="'+(H/2)+'" text-anchor="middle" fill="#98a2b3" font-size="14">'+esc(msg)+'</text>'; }
  function renderRank(id,items){
    const el=$(id); if(!el)return;
    items=safeArray(items);
    if(!items.length){ el.innerHTML='<div class="empty">暂无数据</div>'; return; }
    const max=Math.max(1,...items.map(x=>Number(x.requests||0)));
    el.innerHTML=items.map(it=>{
      const label=it.label||it.key||'未标记';
      const width=Math.max(2,Number(it.requests||0)/max*100);
      return '<div class="rank-row"><div><div class="rank-label" title="'+esc(label)+'">'+esc(label)+'</div><div class="rank-sub">Token '+shortNum(it.total_tokens||0)+' · 延迟 '+ms(it.avg_latency_ms||0)+'</div></div><div class="rank-val">'+shortNum(it.requests||0)+'</div><div class="bar"><i style="width:'+width.toFixed(1)+'%"></i></div><div class="rank-fail">失败 '+pct(it.failure_rate||0)+'</div></div>';
    }).join('');
  }
  function renderHeatmap(payload,series){
    const el=$('heatmap'); if(!el)return;
    const cells=safeArray(payload&&payload.cells);
    if(cells.length){
      const grid=[]; for(let d=0;d<7;d++){ grid[d]=[]; for(let h=0;h<24;h++)grid[d][h]=0; }
      cells.forEach(c=>{ const d=Number(c.dow||0), h=Number(c.hour||0); if(d>=0&&d<7&&h>=0&&h<24)grid[d][h]=Number(c.requests||0); });
      const max=Number((payload.max&&payload.max.requests)||0)||Math.max(0,...grid.flat());
      if(max<=0){ el.innerHTML='<div class="heat-empty">暂无可展示的小时分布数据</div>'; return; }
      drawHeatmapGrid(el,grid,max,'后端聚合');
      return;
    }
    const recent=safeArray(payload); series=safeArray(series);
    const grid=[]; for(let d=0;d<7;d++){ grid[d]=[]; for(let h=0;h<24;h++)grid[d][h]=0; }
    recent.forEach(ev=>{ const t=new Date(ev.requested_at); if(!isNaN(t)){ grid[t.getDay()][t.getHours()] += 1; } });
    if(!recent.length && series.length){ series.forEach(p=>{ const t=new Date(p.ts); if(!isNaN(t)){ grid[t.getDay()][t.getHours()] += Number(p.requests||0); } }); }
    const max=Math.max(0,...grid.flat());
    if(max<=0){ el.innerHTML='<div class="heat-empty">暂无可展示的小时分布数据</div>'; return; }
    drawHeatmapGrid(el,grid,max,'本地近似');
  }
  function drawHeatmapGrid(el,grid,max,source){
    const days=['周日','周一','周二','周三','周四','周五','周六'];
    let html='<div class="heatmap-grid"><div></div>';
    for(let h=0;h<24;h++)html+='<div class="heat-head">'+h+'</div>';
    for(let d=0;d<7;d++){
      html+='<div class="heat-day">'+days[d]+'</div>';
      for(let h=0;h<24;h++){
        const v=grid[d][h]||0;
        const a=v/max;
        const color=heatColor(a);
        html+='<div class="heat-cell" title="'+days[d]+' '+h+':00：'+shortNum(v)+' 次 · '+esc(source||'')+'" style="background:'+color+'">'+(v?shortNum(v):'')+'</div>';
      }
    }
    html+='</div>';
    el.innerHTML=html;
  }
  function heatColor(a){
    a=Math.max(0,Math.min(1,Number(a||0)));
    if(a===0)return '#eef2ff';
    const l=96-a*42;
    return 'hsl(221 83% '+l.toFixed(0)+'%)';
  }
`
