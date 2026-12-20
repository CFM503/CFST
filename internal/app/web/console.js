'use strict';

const $ = id => document.getElementById(id);
const unit = 'MiB/s';
const directions = {down:'下载', up:'上传', both:'双向'};
const form = $('plan');
const storageKey = 'cfst.web.plan.v4.1';
let config, plan, batches = [], selected, status = {Status:'idle', Live:{}};
let online = false, pending = false, inHistory = false;
let actionError = '', historyError = '', configError = '';
let toastTimer, pollTimer, revision = 0, historyRequest = 0;

function node(tag, text, cls) {
  const el = document.createElement(tag);
  if (text != null) el.textContent = text;
  if (cls) el.className = cls;
  return el;
}

function icon(name) {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  const use = document.createElementNS(ns, 'use');
  use.setAttribute('href', '#' + name);
  svg.append(use);
  return svg;
}

function toast(message) {
  clearTimeout(toastTimer);
  $('toast').textContent = message;
  $('toast').hidden = false;
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, 2500);
}

function timeText(value, date = true) {
  const t = new Date(value);
  const part = n => String(n).padStart(2, '0');
  const prefix = date ? [t.getFullYear(), part(t.getMonth()+1), part(t.getDate())].join('-') + '  ' : '';
  return prefix + [t.getHours(), t.getMinutes(), t.getSeconds()].map(part).join(':');
}

function duration(seconds) {
  return (seconds >= 60 ? Math.floor(seconds/60) + ' 分 ' : '') + seconds % 60 + ' 秒';
}

function estimate(p) {
  if (!p.Max) return null;
  const pool = Math.min(p.Max, p.Pool || p.Max);
  const top = Math.min(pool,p.Top);
  const fast = pool > top ? pool * (p.Quick + p.Warmup) : 0;
  return (fast + top * p.Rounds * (p.Duration + p.Warmup)) * (p.Mode === 'both' ? 2 : 1);
}

function active() {
  return status.Status === 'running' || status.Status === 'stopping';
}

async function request(path, data) {
  const opts = data === undefined ? {} : {
    method:'POST', headers:{'Content-Type':'application/json','X-CFST':'1'}, body:JSON.stringify(data)
  };
  const res = await fetch('/api/' + path, {...opts,signal:AbortSignal.timeout(15000)});
  if (!res.ok) throw new Error((await res.text()).trim() || '请求失败');
  return res.json();
}

function showError() {
  const msg = [configError, historyError, actionError, !inHistory && status.Error].filter(Boolean).join(' · ');
  $('message').textContent = msg;
  $('message').hidden = !msg;
}

function fillPlan(values) {
  for (const [name,value] of Object.entries(values)) {
    const field = form.elements.namedItem(name);
    if (field.type === 'checkbox') field.checked = value;
    else field.value = value;
  }
  checkPlan();
}

function readPlan() {
  const p = {};
  for (const name of Object.keys(config.Defaults)) {
    const field = form.elements.namedItem(name);
    if (field.type === 'checkbox') p[name] = field.checked;
    else if (field.type === 'number') p[name] = field.valueAsNumber;
    else p[name] = field.value.trim();
  }
  return p;
}

function checkPlan() {
  const p = readPlan();
  const fields = form.elements;
  const validIP = value => {
    const octets = value.split('.');
    return octets.length === 4 && octets.every(n => /^(0|[1-9]\d{0,2})$/.test(n) && +n < 256);
  };
  const parsed = /^wss?:\/\/([\d.]+):(\d+)(?:\/[\w./~-]*)?$/.exec(p.Up);
  fields.Up.setCustomValidity(parsed && validIP(parsed[1]) && +parsed[2] > 0 && +parsed[2] <= 65535 ? '' : '请填写 ws://IPv4:端口 或 wss://IPv4:端口，可带路径');
  fields.Compare.setCustomValidity(!p.Compare || validIP(p.Compare) ? '' : '请填写有效的 IPv4 地址');
  fields.FakeHost.setCustomValidity(/^[A-Za-z0-9][A-Za-z0-9.-]*(:\d{1,5})?$/.test(p.FakeHost) ? '' : '请填写域名，可带端口');
  fields.Warmup.setCustomValidity(p.Warmup + Math.max(p.Duration,p.Quick) <= 120 ? '' : '单次时长与预热合计最多 120 秒');
  const seconds = estimate(p);
  $('settingsNote').textContent = !form.matches(':valid') ? '请检查输入的地址、范围或时长。' :
    (seconds ? '满额传输 ' + duration(seconds) + '，按 30 MiB/s 约 ' + (seconds * 30 / 1024).toFixed(1) + ' GiB。' : '将覆盖所有内置 /24 网段。') + ' 设置保存在此浏览器。';
}

$('settings').onclick = () => {
  fillPlan(plan);
  $('preferences').showModal();
};
$('dismiss').onclick = () => $('preferences').close();
$('reset').onclick = () => fillPlan(config.Defaults);
form.oninput = checkPlan;
form.onsubmit = e => {
  e.preventDefault();
  plan = readPlan();
  let message = '测速设置已保存';
  try {
    localStorage.setItem(storageKey,JSON.stringify({defaults:config.Defaults,plan}));
  } catch { message = '设置仅在当前页面生效'; }
  actionError = '';
  $('preferences').close();
  render();
  toast(message);
};

async function loadConfig() {
  config = await request('config');
  plan = config.Defaults;
  try {
    const saved = JSON.parse(localStorage.getItem(storageKey));
    if (saved && JSON.stringify(saved.defaults) === JSON.stringify(config.Defaults)) {
      plan = saved.plan;
      fillPlan(plan);
      if (!form.matches(':valid')) plan = config.Defaults;
    }
  } catch { plan = config.Defaults; }
  for (const option of form.elements.Mode.options) {
    option.disabled = !config.HasOrigin && option.value !== 'down';
  }
  $('version').textContent = 'v' + config.Version;
  $('modeHint').textContent = config.HasOrigin ? '使用本机配置中的 VPS 测速服务。' : '默认通过 GoWay 下载 OVH 文件。在 .cfst.local.json 中配置 origin 后可测上传。';
  configError = '';
}

function showBatches() {
  $('batchCount').textContent = batches.length + ' 批';
  const list = $('batchList');
  list.replaceChildren();
  if (!batches.length) list.append(node('div','暂无完整排名','placeholder'));
  for (const batch of batches) {
    const button = node('button');
    button.setAttribute('aria-pressed',String(batch.ID === selected));
    button.append(node('span',timeText(batch.Started)),node('span',batch.Rows.length+' 条'),
      node('small',directions[batch.Mode] + ' · ' + batch.Rows[0].IP + ' · ' + batch.Rows[0].Rate.toFixed(2) + ' ' + unit));
    button.onclick = () => {
      selected = batch.ID;
      for (const b of list.children) b.setAttribute('aria-pressed',String(b === button));
      render();
    };
    list.append(button);
  }
}

async function loadHistory(latest = false) {
  const id = ++historyRequest;
  try {
    const rows = await request('history');
    if (id !== historyRequest) return;
    batches = rows;
    if (latest || !batches.some(x=>x.ID === selected)) selected = batches[0]?.ID;
    historyError = '';
    showBatches();
  } catch (e) { historyError = e.message; }
}

async function syncStatus(value) {
  const finished = value.Status === 'done' && (status.Status !== 'done' || status.Started !== value.Started);
  status = value;
  online = true;
  if (finished) await loadHistory(!inHistory);
}

function schedulePoll() {
  clearTimeout(pollTimer);
  pollTimer = setTimeout(poll,active() ? 750 : 3000);
}

async function poll() {
  const id = revision;
  try {
    const value = await request('status');
    if (id !== revision) return;
    if (!online || !config) {
      try { await loadConfig(); } catch (e) { configError = e.message; }
    }
    await syncStatus(value);
  } catch {
    if (id === revision) online = false;
  } finally {
    if (id === revision) {
      render();
      schedulePoll();
    }
  }
}

$('action').onclick = async () => {
  if (pending || !online) return;
  revision++;
  pending = true;
  actionError = '';
  clearTimeout(pollTimer);
  render();
  try {
    const value = active() ? await request('stop',{Started:status.Started}) : await request('start',plan);
    await syncStatus(value);
  } catch (e) {
    actionError = e.message;
  } finally {
    pending = false;
    render();
    schedulePoll();
  }
};

$('refresh').onclick = async () => {
  $('refresh').disabled = true;
  await loadHistory();
  $('refresh').disabled = false;
  render();
};

function page() {
  inHistory = location.hash === '#history';
  tableKey = null;
  $('title').textContent = inHistory ? '历史排名' : 'GoWay 线路优选';
  $('historyCard').hidden = $('refresh').hidden = !inHistory;
  $('settings').hidden = $('action').hidden = $('progress').hidden = inHistory;
  $('more').hidden = inHistory;
  $('source').hidden = !inHistory;
  $(inHistory ? 'historyNav' : 'homeNav').setAttribute('aria-current','page');
  $(inHistory ? 'homeNav' : 'historyNav').removeAttribute('aria-current');
  window.scrollTo(0,0);
  render();
}
window.addEventListener('hashchange', () => {
  page();
  if (inHistory) $('refresh').click();
});

function step(name, title, label, state, done, total) {
  const item = node('div',null,'step '+state);
  const badge = node('span',null,'badge');
  badge.append(icon(state === 'complete' ? 'check' : name));
  const content = node('div');
  content.append(node('b',title));
  if (state === 'active' && total > 0) {
    const meter = node('progress');
    meter.max = total;
    meter.value = done;
    meter.setAttribute('aria-label',title);
    content.append(meter);
  }
  const value = node('small');
  if (typeof label === 'number') value.append(node('strong',label),' 个');
  else value.textContent = label;
  item.append(badge,content,value);
  return item;
}

function showProgress(p) {
  if (!p) return;
  const l = status.Live;
  const running = active();
  const stage = l.Stage === 'retry' ? (l.Round ? 'deep':'quick') : l.Stage;
  const finished = status.Status === 'done' && JSON.stringify(status.Plan) === JSON.stringify(plan);
  const names = {idle:'待开始',running:'测速中',stopping:'正在停止',done:'已完成',stopped:'已停止',failed:'未完成'};
  $('phase').textContent = l.Stage === 'retry' && status.Status === 'running' ? '限流等待' :
    status.Status === 'done' && !finished ? '待开始' : names[status.Status];
  $('phase').className = 'tag ' + (running ? 'active' : finished ? 'ok' : status.Status === 'failed' ? 'error' : '');
  const limit = p.Max || Infinity;
  const pool = Math.min(p.Pool || Infinity,limit);
  const top = Math.min(pool,p.Top);
  const reserve = !p.Max || !p.Pool || pool <= top ? 0 : Math.min(p.Neighbors, Math.floor(pool/3),pool-top,limit-pool);
  const labels = [
    ['handshake','globe','握手筛选',p.Max || '全部'],
    ['quick','bolt','吞吐快测',pool <= top ? '跳过' : isFinite(pool) ? pool:'全部'],
    ['expand','expand','网段扩探',reserve || '关闭'],
    ['deep','layers','多轮深测',top + ' 个 × ' + p.Rounds + ' 轮']
  ];
  const items = labels.map(([key,symbol,title,count])=>{
    let state = '';
    if (running || finished) {
      const pastQuick = stage === 'deep' || finished;
      if (key === 'handshake' && l.Checked) count = l.Passed + ' / ' + l.Checked + ' 通过';
      if (key === 'quick' && l.QuickTotal) count = l.QuickDone + ' / ' + l.QuickTotal;
      if (key === 'quick' && pastQuick && !l.QuickTotal) count = '跳过';
      if (key === 'expand' && l.ExpandTotal) count = l.Expanded + ' / ' + l.ExpandTotal;
      if (key === 'expand' && pastQuick && !l.ExpandTotal) count = '跳过';
      if (key === 'deep' && finished) count = l.Total / p.Rounds + ' 个 × ' + p.Rounds + ' 轮';
      if (key === stage && running) {
        state = 'active';
        if (stage === 'deep') title += ' · 第 ' + l.Round + ' 轮';
        count = l.Done + ' / ' + l.Total + (stage === 'handshake' ? ' · 通过 ' + l.Passed : '');
      } else if (pastQuick || (stage !== 'handshake' && stage && key === 'handshake') ||
                 (key === 'expand' && l.ExpandTotal && l.Expanded === l.ExpandTotal)) {
        state = count === '关闭' || count === '跳过' ? '' : 'complete';
      }
    }
    return step(symbol,title,count,state,l.Done,l.Total);
  });
  $('steps').replaceChildren(...items);
  const foot = node('span');
  const timing = (running || finished) && status.Started;
  foot.append(icon('clock'), timing ? '已用时间' : '预计纯传输');
  const seconds = timing ? Math.max(0,Math.floor(((status.Ended || Date.now())-status.Started)/1000)) : estimate(p);
  $('duration').replaceChildren(foot,node('strong',seconds ? duration(seconds) : timing ? '0 秒':'按实际候选数'));
}

async function copyParams(text, button) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const input = node('textarea');
    input.value = text;
    document.body.append(input);
    input.select();
    const copied = document.execCommand('copy');
    input.remove();
    if (!copied) {
      window.prompt('手动复制 GoWay 参数',text);
      return;
    }
  }
  button.replaceChildren(icon('check'),'已复制');
  toast('已复制 GoWay 连接参数');
  setTimeout(()=>button.replaceChildren(icon('copy'),'复制参数'),1800);
}

let tableKey;
function showRows(batch, running) {
  const latest = status.Live.Latest || [];
  const rows = running ? latest : (batch?.Rows || []);
  if (tableKey === rows) return;
  tableKey = rows;
  const both = batch?.Mode === 'both';
  $('tableTitle').textContent = running ? '最近实测' : inHistory ? '批次排名' : '最近排名';
  $('tableDate').textContent = running ? '按完成时间倒序' : batch ? timeText(batch.Started) : '';
  $('source').textContent = batch ? (batch.Source === 'vps' ? 'VPS 直测' : batch.Source.replace('tunnel+','')) : '';
  const headers = running ? ['阶段','IP 地址','机房','下载 (MiB/s)','上传 (MiB/s)','结果'] :
    ['排名','IP 地址','机房',both ? '综合 (MiB/s)' : (directions[batch?.Mode] || '吞吐')+' (MiB/s)',...(both?['下载 / 上传']:[]),'P10 (MiB/s)','断流','握手','GoWay'];
  const tr = node('tr');
  for (const name of headers) tr.append(node('th',name));
  $('columns').replaceChildren(tr);
  $('rows').classList.toggle('measuring',running);
  $('emptyTable').hidden = rows.length > 0;
  $('emptyTable').textContent = running ? '正在等待本次测量结果' : '完成测速后可查看线路排名';
  const highest = running ? 0 : Math.max(0,...rows.map(r=>r.Rate));
  const result = document.createDocumentFragment();
  rows.forEach((r,i)=>{
    const row = node('tr');
    const first = node('td');
    if (running) first.textContent = r.Round ? '深测 · 第 '+r.Round+' 轮' : '快测';
    else first.append(node('span',i+1,'num'));
    const ip = node('td');
    ip.append(node('span',r.IP,'ip'));
    if (!running && i === 0 && rows.length > 1) ip.append(node('span','首选','pill'));
    if (r.IP === (running ? status.Plan.Up.split('/')[2].split(':')[0] : batch.Baseline)) ip.append(node('span','基准','pill base'));
    row.append(first,ip,node('td',r.Colo || '—','colo'));
    if (running) {
      row.append(node('td',r.Down ? r.Down.toFixed(2):'—'),node('td',r.Up ? r.Up.toFixed(2):'—'),node('td',r.Failed ? '未通过':'完成'));
    } else {
      const cell = node('td');
      const speed = node('div',null,'rate');
      const bar = node('progress');
      bar.max = highest;
      bar.value = r.Rate;
      bar.setAttribute('aria-label','吞吐速率');
      speed.append(node('strong',r.Rate.toFixed(2)),bar);
      cell.append(speed);
      row.append(cell);
      if (both) row.append(node('td',r.Down.toFixed(2)+' / '+r.Up.toFixed(2)));
      const copy = node('button',null,'copy');
      copy.disabled = !r.Params;
      copy.title = r.Params || '该批次未保存有效连接参数';
      copy.setAttribute('aria-label','复制 '+r.IP+' 的 GoWay 参数');
      copy.append(icon('copy'),'复制参数');
      copy.onclick = () => copyParams(r.Params,copy);
      const action = node('td');
      action.append(copy);
      row.append(node('td',r.P10.toFixed(2)),node('td',r.Stalls+' 秒'),node('td',r.Handshake+' ms'),action);
    }
    Array.from(row.cells).forEach((cell,index)=>{
      cell.dataset.label = headers[index].replace(' (MiB/s)','');
    });
    result.append(row);
  });
  $('rows').replaceChildren(result);
}

// Live points use time on the horizontal axis. Archived samples use their
// original measurement order; the two series have different units of time.
const canvas = $('graph');
let plot = {data:[], live:false}, positions = [], hover = -1;
function chart(batch, live) {
  const l = status.Live;
  const data = live ? (l.Points || []).map(p=>({
    At:p.At,IP:p.IP,[p.Direction==='up'?'Up':'Down']:p.Rate
  })) : (batch?.Trend || []);
  const last = data.at(-1);
  const peak = data.length ? Math.max(...data.map(p=>Math.max(p.Down||0,p.Up||0))) : null;
  const current = l.Direction === 'up' ? 'Up' : 'Down';
  const instant = last && last.IP === l.IP && l.Direction && Date.now()-last.At < 3500 ? last[current] : null;
  function stat(text,value) {
    const box = node('div');
    box.append(node('span',text),node('strong',value == null ? '—' : value.toFixed(2)),node('small',unit));
    return box;
  }
  const mode = live ? status.Plan.Mode : (batch?.Mode || plan?.Mode);
  const measuring = live && active();
  const leader = batch?.Rows[0];
  $('metrics').replaceChildren(
    measuring ? stat(l.Direction ? '实时'+directions[l.Direction] : '实时速率',instant) :
      live ? stat('最近采样',last?.Down ?? last?.Up) : stat((mode === 'both' ? '首位综合' : '首位'+(directions[mode]||'下载'))+'速率',leader?.Rate),
    stat(live ? '隧道峰值' : '单次最高均速',peak)
  );
  $('chartTag').textContent = live ? (measuring ? '实时' : '本次测速') : batch ? (inHistory ? '历史批次' : '上次测速') : '等待数据';
  $('chartTag').className = live ? 'tag active' : 'tag';
  $('chartNote').textContent = live ? '隧道速率含预热和协议开销，排名采用接收端有效吞吐量。' :
    batch ? '横轴为实测顺序，曲线显示每次传输的平均速率。' : '测速开始后按秒采集隧道速率。';
  $('emptyPlot').hidden = !!data.length;
  $('emptyPlot').textContent = live ? '等待隧道传输数据' : batch ? '该批次没有逐次测速数据' : '开始测速后显示实时速率';
  if (plot.live !== live || plot.batch !== batch?.ID) hover = -1;
  plot = {data,live,batch:batch?.ID};
  paint();
}

function paint() {
  const {data,live} = plot;
  const width = canvas.clientWidth, height = canvas.clientHeight;
  if (!width || !height) return;
  const scale = window.devicePixelRatio || 1;
  canvas.width = Math.round(scale*width);
  canvas.height = Math.round(scale*height);
  const ctx = canvas.getContext('2d');
  ctx.scale(scale,scale);
  const left=38, right=width-24, top=14, bottom=height-25;
  const peak = Math.max(1,...data.map(p=>Math.max(p.Down||0,p.Up||0)));
  const steps = 4;
  const magnitude = 10**Math.floor(Math.log10(peak/steps));
  const step = ([1,1.5,2,2.5,3,4,5,6,8,10].find(n=>n*magnitude*steps>=peak) || 10) * magnitude;
  const x = fraction => left+(right-left)*fraction;
  const y = rate => bottom-(bottom-top)*rate/(step*steps);
  ctx.font = '12px "Segoe UI", Arial, sans-serif';
  ctx.fillStyle='#79869c';
  ctx.textAlign='right';
  ctx.textBaseline='middle';
  for(let i=0; i<=steps; i++) {
    const dy=y(i*step);
    ctx.fillText(String(+(i*step).toFixed(2)),left-10,dy);
    ctx.strokeStyle='#e2e8f3';
    ctx.setLineDash(i ? [4,4] : []);
    ctx.beginPath();
    ctx.moveTo(left,dy);
    ctx.lineTo(right,dy);
    ctx.stroke();
  }
  ctx.setLineDash([]);
  const tooltip = $('tooltip');
  tooltip.hidden = true;
  if (!data.length) { positions=[]; return; }
  const first = data[0].At;
  const span = Math.max(data.at(-1).At-first,1000);
  positions = data.map((p,i)=>x(data.length===1 ? .5 : live ? (p.At-first)/span : i/(data.length-1)));
  ctx.textAlign='center';
  let nextLabel = 0;
  for(let i=0;i<data.length;i++) {
    if (positions[i] < nextLabel) continue;
    ctx.fillText(live ? timeText(data[i].At,false) : String(i+1),positions[i],bottom+17);
    nextLabel = positions[i] + (live ? 82 : 60);
  }

  for (const [key,color] of [['Down','#335ff5'],['Up','#05aa98']]) {
    const has = p => live ? p[key] != null : p[key]>0;
    const gradient = ctx.createLinearGradient(0,top,0,bottom);
    gradient.addColorStop(0,color+'36');
    gradient.addColorStop(1,color+'04');
    for(let i=0;i<data.length;) {
      if(!has(data[i])) { i++; continue; }
      const start=i;
      ctx.beginPath();
      ctx.moveTo(positions[i],y(data[i][key]));
      while (++i<data.length && has(data[i])) {
        if (live && (data[i].At-data[i-1].At>1800 || data[i].IP!==data[i-1].IP)) break;
        const mid = (positions[i-1]+positions[i])/2;
        ctx.bezierCurveTo(mid,y(data[i-1][key]),mid,y(data[i][key]),positions[i],y(data[i][key]));
      }
      ctx.lineWidth=2.5;
      ctx.strokeStyle=color;
      ctx.stroke();
      ctx.lineTo(positions[i-1],bottom);
      ctx.lineTo(positions[start],bottom);
      ctx.closePath();
      ctx.fillStyle=gradient;
      ctx.fill();
      for (let j=start;j<i;j++) {
        if (data.length>32 && i-start>1 && j!==hover && j!==data.length-1) continue;
        ctx.beginPath();
        ctx.arc(positions[j],y(data[j][key]),j===hover ? 5:3.4,0,Math.PI*2);
        ctx.fillStyle='#fff';
        ctx.fill();
        ctx.lineWidth=2;
        ctx.stroke();
      }
    }
  }
  if (hover<0 || hover>=data.length) return;
  const point=data[hover];
  const title = live ? timeText(point.At,false) : (point.Round ? '深测 · 第 '+point.Round+' 轮':'快测');
  const lines = [title + '   ' + point.IP];
  for(const key of ['Down','Up']) {
    if(live ? point[key]!=null : point[key]>0) lines.push(directions[key.toLowerCase()]+'  '+point[key].toFixed(2)+' '+unit);
  }
  tooltip.textContent = lines.join('\n');
  tooltip.hidden = false;
  tooltip.style.left = Math.max(0,Math.min(width-tooltip.offsetWidth,positions[hover]-tooltip.offsetWidth/2))+'px';
  tooltip.style.top = Math.max(0,y(Math.max(point.Down || 0,point.Up || 0))-tooltip.offsetHeight-12)+'px';
}
canvas.onpointermove = e => {
  if (!positions.length) return;
  const pos = e.clientX - canvas.getBoundingClientRect().left;
  const nearest = positions.reduce((best,x,i)=>Math.abs(pos-x)<Math.abs(pos-positions[best]) ? i : best,0);
  if (hover !== nearest) { hover=nearest; paint(); }
};
canvas.onpointerleave = () => { hover=-1; paint(); };
new ResizeObserver(paint).observe(canvas);

function render() {
  const running = active();
  const p = running ? status.Plan : plan;
  const batch = inHistory ? batches.find(x=>x.ID === selected) : batches[0];
  const live = !inHistory && (running || status.Status === 'done' || (status.Live.Points?.length > 0));
  $('connection').textContent = online ? '本机在线' : '连接中断';
  $('connection').classList.toggle('off',!online);
  $('settings').disabled = !plan || running || pending;
  $('action').disabled = !online || !p || pending || status.Status === 'stopping';
  $('action').classList.toggle('stop',running);
  $('action').querySelector('use').setAttribute('href',running ? '#stop' : '#play');
  $('action').querySelector('span').textContent = status.Status === 'stopping' ? '正在停止' : running ? '停止测速' : '开始测速';
  const route=$('endpoint');
  route.replaceChildren();
  if (inHistory) {
    if (batch) route.append(icon('history'),timeText(batch.Started),node('i'),directions[batch.Mode],node('i'),'基准 '+batch.Baseline);
    else route.textContent = '暂无完整测速批次';
  } else if (running) {
    const l=status.Live;
    route.append(icon('pulse'),l.IP || '正在握手',node('i'),l.Colo || 'GoWay',node('i'),'已通过握手 '+l.Passed+' / '+l.Checked);
  } else if (p) {
    route.append(icon('server'),p.Up || '请设置上游地址',node('i'),p.FakeHost || '请设置 Host',node('i'),directions[p.Mode]+'测速');
  }
  if (!inHistory) showProgress(p);
  chart(batch,live);
  showRows(batch, !inHistory && running);
  showError();
}

async function init() {
  await Promise.all([loadHistory(true),poll()]);
  page();
}
init();
