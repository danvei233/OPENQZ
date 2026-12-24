export function init() {}
export async function get(name) {
  return () => ({ mount: (root, api) => mount(root, api, name === './Settings', name === './Actions') });
}

const section = __SECTION__;
const titles = { lifecycle: '虚拟机', provisioning: '实例开通', media: '镜像与启动介质', 'web-site': 'Web 建站', guestagent: 'GuestAgent', network: '网络', storage: '存储', 'port-mapping': '端口映射', snapshot: '快照', backup: '备份' };
const states = { ready:'已就绪', provisioning:'创建中', deleting:'删除中', failed:'失败', retained:'已保留', Running: '运行中', Off: '已关机', Paused: '暂停', normal: '正常转发', rescue: '灾备转发', available: '可用', missing: '规则缺失', drifted: '规则发生变化', unknown: '待核验' };

function node(tag, text, className) {
  const element = document.createElement(tag);
  if (text != null) element.textContent = String(text);
  if (className) element.className = className;
  return element;
}

function button(text, action) {
  const element = node('button', text);
  element.type = 'button';
  element.onclick = action;
  return element;
}

function card(parent, title) {
  const element = node('section', null, 'ice-card');
  element.append(node('h2', title));
  parent.append(element);
  return element;
}

function table(parent, headers, rows, empty = '暂无数据') {
  const wrapper = node('div', null, 'table-scroll');
  if (!rows.length) {
    wrapper.append(node('p', empty));
    parent.append(wrapper);
    return;
  }
  const element = node('table');
  const head = element.createTHead().insertRow();
  headers.forEach(label => head.append(node('th', label)));
  const body = element.createTBody();
  for (const values of rows) {
    const row = body.insertRow();
    for (const value of values) {
      const cell = row.insertCell();
      if (value instanceof Node) cell.append(value);
      else cell.textContent = Array.isArray(value) ? value.join(' · ') : String(value ?? '—');
    }
  }
  wrapper.append(element);
  parent.append(wrapper);
}

function bytes(value) {
  if (value == null) return '—';
  const size = Number(value);
  const unit = size >= 1099511627776 ? ['TiB', 1099511627776] : ['GiB', 1073741824];
  return `${(size / unit[1]).toFixed(1)} ${unit[0]}`;
}

function metric(parent, label, value) {
  const element = node('div', null, 'metric');
  element.append(node('span', label), node('strong', value ?? '—'));
  parent.append(element);
}

function statusPill(value) {
  return node('span', states[value] || value || '待上报', 'status-pill' + (['Running','normal','online','rescue','available'].includes(value) ? '' : ['missing','drifted'].includes(value) ? ' warn' : ' idle'));
}

function capacity(parent, label, used, total, detail, count = false) {
  const panel=node('div',null,'capacity');
  const head=node('div',null,'capacity-head');
  const percent=total>0 ? Math.min(100,Math.max(0,used/total*100)) : 0;
  head.append(node('span',label),node('strong',total>0 ? `${percent.toFixed(1)}%` : '待配置'));
  const bar=node('progress',null,percent>=85 ? 'high' : '');bar.max=100;bar.value=percent;bar.setAttribute('aria-label',label);
  panel.append(head,bar,node('small',`${count ? used : bytes(used)} / ${count ? total : bytes(total)} · ${detail}`));parent.append(panel);
}

function compoundCapacity(parent, row) {
  const total = Number(row.size || 0);
  const physical = row.free == null ? null : Math.max(0, total - Number(row.free));
  const values = [
    [typeof pveMode==='undefined'?'已分配':'接管磁盘已分配', row.allocated, 'allocated'],
    [typeof pveMode==='undefined'?'文件实际占用':'接管磁盘实际占用', row.used, 'files'],
    ['卷物理占用', physical, 'physical'],
  ];
  const panel = node('div', null, 'compound-capacity');
  panel.append(node('strong', row.draining ? row.path + '（不再新加）' : row.path));
  if (row.error) { parent.append(panel); return; }
  const chart = node('div',null,'compound-chart');
  chart.setAttribute('aria-hidden','true');
  const legend = node('dl',null,'compound-legend');
  for (const [label, value, kind] of values) {
    const percentage = total > 0 && value != null ? value / total * 100 : null;
    const track = node('div', null, `compound-track ${kind}`);
    const fill = node('span');
    fill.style.width = `${Math.min(100, Math.max(0,percentage || 0))}%`;
    track.append(fill);
    chart.append(track);
    legend.append(node('dt',label,kind),node('dd', value == null ? '未上报' : `${bytes(value)}${percentage == null ? '' : ` · ${percentage.toFixed(1)}%`}`));
  }
  panel.append(chart,legend);
  panel.append(node('small', `卷总量 ${bytes(total)} · 物理剩余 ${bytes(row.free)} · 可分配 ${bytes(row.available)}`));
  parent.append(panel);
}

function field(parent, label, value = '', type = 'text') {
  const wrapper = node('label', null, 'field');
  const input = node(type === 'textarea' ? 'textarea' : 'input');
  if (type !== 'textarea') input.type = type;
  input.value = value ?? '';
  if (type === 'number') input.min = '0';
  if (type === 'checkbox') input.checked = Boolean(value);
  if (type === 'textarea') input.rows = 3;
  wrapper.append(node('span', label), input);
  parent.append(wrapper);
  return input;
}

async function loadInto(parent, loader) {
  const status = node('p', '正在读取…');
  parent.append(status);
  try {
    await loader();
    status.remove();
  } catch (error) {
    status.textContent = error.message || String(error);
    status.setAttribute('role', 'alert');
    status.append(' ', button('重试', () => { status.remove(); loadInto(parent, loader); }));
  }
}

function mount(root, api, settings, editing) {
  const hostAPI = api;
  api = {
    ...hostAPI,
    editing,
    refreshing: false,
    call(name, input = {}) {
      if (['settings', 'saveSettings', 'listMediaMeta', 'saveMediaMeta', 'testRouter', 'startOperation', 'operationStatus'].includes(name)) return hostAPI.call(name, input);
      const { instanceId, ...params } = input;
      if (api.refreshing) params.refresh = true;
      return hostAPI.call('pageQuery', { operation: name, instanceId: instanceId == null ? '' : String(instanceId), params });
    },
  };
  const style = node('style');
  style.textContent = `
    .toolbar{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
    .toolbar h1{margin:0 auto 0 0;font-size:22px}
    .metrics{display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:12px}
    .metric{display:grid;gap:8px;padding:16px;background:var(--secondary);border-radius:10px}
    .metric span,.field>span{color:var(--muted)}.metric strong{font-size:20px;font-weight:600}
    [hidden]{display:none!important}.field{display:grid;gap:7px}.form-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(230px,1fr));gap:16px}
    input,select,textarea{width:100%;font:inherit;color:inherit;background:var(--secondary);border:1px solid var(--edge);border-radius:8px;padding:9px 11px}
    input[type=checkbox]{width:20px;height:20px}.table-scroll{overflow:auto}td{vertical-align:top}
    button:disabled{opacity:.5;cursor:wait}.pool-editor{display:grid;gap:16px;padding:16px;border:1px solid var(--edge);border-radius:10px}
    :root{--accent:#588cf5;--good:#42b89a;--warn:#e6a44b}
    body{padding:24px;background:var(--bg)}.toolbar{margin-bottom:6px}.toolbar h1{font-size:23px;letter-spacing:-.5px}
    .ice-card{padding:20px;gap:16px;border-radius:14px}.ice-card h2{font-size:14px;font-weight:600}
    .metric{padding:18px 20px;background:color-mix(in srgb,var(--accent) 5%,var(--card));border:1px solid var(--edge);border-radius:12px;min-width:0}
    .metric span{font-size:12px}.metric strong{font-size:24px;line-height:1.3;overflow-wrap:anywhere;font-variant-numeric:tabular-nums}
    th{font-size:12px;background:var(--secondary)}td{font-size:13px;padding-block:13px}tbody tr:last-child td{border-bottom:0}
    .capacity{display:grid;gap:10px;padding:16px;background:var(--secondary);border-radius:10px}.capacity-head{display:flex;justify-content:space-between;gap:12px;font-size:13px}
    .compound-capacity{display:grid;gap:12px;padding:16px;background:var(--secondary);border-radius:10px}.compound-capacity>strong{font-size:13px;overflow-wrap:anywhere}.compound-capacity-line{display:grid;gap:6px}.compound-capacity-line .capacity-head{font-size:12px}.compound-capacity small{color:var(--muted)}.pool-directory-list{display:grid;grid-template-columns:repeat(auto-fit,minmax(280px,1fr));gap:12px}.pool-scan-list{display:grid;gap:10px}.pool-scan-row{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:12px;border:1px solid var(--edge);border-radius:10px}
    .compound-track{height:10px;border-radius:8px;overflow:hidden;background:var(--edge)}.compound-track span{display:block;height:100%;border-radius:inherit}.compound-track.allocated span{background:#8b7cf6}.compound-track.files span{background:#43b89a}.compound-track.physical span{background:#e6a44b}
    .compound-chart{border-radius:4px;overflow:hidden;display:grid;gap:1px}.compound-chart .compound-track{height:5px;border-radius:0}.compound-legend{display:grid;grid-template-columns:auto 1fr;gap:5px 8px;margin:0;font-size:12px}.compound-legend dd{margin:0;text-align:right;font-variant-numeric:tabular-nums}.compound-legend dt::before{content:'';display:inline-block;width:8px;height:8px;margin-right:7px;background:#8b7cf6}.compound-legend dt.files::before{background:#43b89a}.compound-legend dt.physical::before{background:#e6a44b}.dashboard-content>details{border-bottom:1px solid var(--edge);padding-bottom:12px}.dashboard-content>details>summary{cursor:pointer;font-weight:600;padding:8px 0}.dashboard-content>details>form{padding-top:10px}
    .guest-list tr[aria-selected=true]{background:color-mix(in srgb,var(--accent) 10%,var(--card))}.guest-detail{margin-top:14px}
    .capacity small{color:var(--muted)}progress{appearance:none;width:100%;height:8px;border:0;border-radius:8px;overflow:hidden;background:var(--edge)}progress::-webkit-progress-bar{background:var(--edge)}progress::-webkit-progress-value{background:var(--accent);border-radius:8px}progress.high::-webkit-progress-value{background:var(--warn)}
    .status-pill{display:inline-flex;align-items:center;gap:7px;padding:4px 9px;border-radius:99px;background:color-mix(in srgb,var(--good) 12%,transparent);color:var(--good);font-size:12px;white-space:nowrap}.status-pill::before{content:'';width:6px;height:6px;border-radius:50%;background:currentColor}.status-pill.idle{color:var(--muted);background:var(--secondary)}.status-pill.warn{color:var(--warn);background:color-mix(in srgb,var(--warn) 12%,transparent)}
    .notice{white-space:pre-wrap;overflow-wrap:anywhere}.primary{background:var(--fg);color:var(--bg)}
  `;
  const toolbar = node('header', null, 'toolbar');
  toolbar.append(node('h1', section === 'host' ? '宿主机设置' : titles[section] + (settings ? '设置' : editing ? '操作' : '')));
  if ((typeof pveMode === 'undefined' || section === 'network') && ['network', 'storage', 'port-mapping', 'snapshot', 'backup', 'media'].includes(section)) toolbar.append(button(settings ? '返回面板' : '设置', () => api.navigate(settings ? 'manage' : 'settings')));
  if (!settings && section !== 'guestagent') toolbar.append(button(editing ? '返回面板' : '操作', () => api.navigate(editing ? 'manage' : 'actions')));
  const content = node('div', null, 'dashboard-content');
  content.style.cssText = 'display:grid;gap:18px';
  root.append(style, toolbar, content);
  if (settings) {
    void loadInto(content, () => section === 'host' ? hostSettings(content, hostAPI) : renderSettings(content, api));
    return;
  }
  const refresh = button('刷新', () => load(true));
  async function load(force) {
    refresh.disabled = true;
    content.replaceChildren();
    api.refreshing = force;
    try { await renderOverview(content, api); }
    finally { api.refreshing = false; refresh.disabled = false; }
  }
  toolbar.append(refresh);
  void load(false);
}

async function renderOverview(root, api) {
  switch (section) {
    case 'network': return renderNetwork(root, api);
    case 'storage': return renderStorage(root, api);
    case 'port-mapping': return renderMappings(root, api);
    case 'lifecycle': return renderMachines(root, api);
    case 'provisioning': return renderProvisioning(root, api);
    case 'media': return renderMedia(root, api);
    case 'guestagent': return renderAgents(root, api);
    case 'web-site': return renderWeb(root, api);
    default: return renderProtection(root, api);
  }
}

async function renderNetwork(root, api) {
  const host = card(root, '母机网络');
  const switches = card(root, '虚拟交换机');
  const guests = card(root, '主机网络');
  const probe = api.editing ? card(root, '连通性测试') : null;
  // Each panel paints independently so a slow host query leaves other controls usable.
  const loaded = Promise.allSettled([
    loadInto(host, async () => table(host, ['接口', 'IPv4', 'IPv6', '网关', 'DNS'], (await api.call('getHostAddresses') || []).map(row => [row.name, row.ipv4, row.ipv6, row.gateway, row.dns]))),
    loadInto(switches, async () => table(switches, ['名称', '类型', '物理网卡'], (await api.call('getHostNetwork') || []).map(row => [row.name, row.type, row.netAdapterName]))),
    loadInto(guests, async () => {
      const machines = await api.call('listInstances') || [];
      table(guests, ['主机', '状态', '网卡 / MAC', '交换机', 'IP 地址'], machines.map(vm => [
        vm.name, statusPill(vm.state),
        (vm.nics || []).map(nic => nic.mac),
        (vm.nics || []).map(nic => nic.switch),
        (vm.nics || []).flatMap(nic => nic.addresses || []),
      ]));
    }),
  ]);
  if (!probe) return loaded;
  const form = node('form', null, 'form-grid');
  const target = field(form, '目标 IP / 主机名', '');
  target.required = true;
  const port = field(form, 'TCP 端口', 443, 'number');
  port.min = '1'; port.max = '65535'; port.required = true;
  const timeout = field(form, '超时（毫秒）', 3000, 'number');
  timeout.min = '100'; timeout.max = '30000'; timeout.required = true;
  const result = node('p', null, 'notice');
  result.setAttribute('role', 'status');
  async function run(name) {
    if (!form.reportValidity()) return;
    ping.disabled = tcp.disabled = true;
    result.textContent = '正在测试…';
    try {
      const value = await api.call(name, { target: target.value.trim(), port: Number(port.value), timeoutMs: Number(timeout.value) });
      result.textContent = `${value.reachable ? '连接成功' : '连接失败'} · ${value.elapsedMs} ms\n${value.rawResponse || ''}`;
    } catch (error) { result.textContent = error.message; }
    finally { ping.disabled = tcp.disabled = false; }
  }
  const ping = button('Ping', () => run('ping'));
  const tcp = button('TCP Ping', () => run('tcpPing'));
  form.onsubmit = event => { event.preventDefault(); void run('ping'); };
  probe.append(form, ping, tcp, result);
  return loaded;
}

async function renderStorage(root, api) {
  const summary = card(root, '存储池容量');
  await loadInto(summary, async () => {
    const [locations, settings] = await Promise.all([api.call('listStoragePools'), api.call('settings')]);
    const pools = [...(settings.storagePools || [])];
    for (const row of locations || []) {
      if (row.draining && !pools.some(pool => String(pool.id) === String(row.poolId))) {
        pools.push({id:row.poolId, name:row.poolName, retired:true});
      }
    }
    for (const pool of pools) {
      const panel = card(root, pool.name);
      const rows = (locations || []).filter(row => String(row.poolId) === String(pool.id));
      const directories = node('div', null, 'pool-directory-list');
      for (const row of rows) {
        const directory = node('div');
        compoundCapacity(directory, row);
        if (row.error) directory.append(statusPill('missing'), node('p', row.error, 'notice'));
        else if (!row.draining) directory.append(statusPill('available'));
        directories.append(directory);
      }
      if (rows.length) panel.append(directories);
      if (pool.limitBytes) capacity(panel, '存储池限额', rows.reduce((sum,row)=>sum+Number(row.allocated || 0),0), Number(pool.limitBytes), '各目录已分配容量合计');
      if (!pool.retired) panel.append(node('p', `容量限额 ${pool.limitBytes ? bytes(pool.limitBytes) : '按物理可用空间'} · 预留 ${bytes(pool.reserveBytes)}`));
    }
    const metrics = node('div', null, 'metrics');
    metric(metrics, '存储池', pools.length);
    metric(metrics, '配置目录', (locations || []).length);
    const totalLimit = pools.reduce((total, pool) => total + Number(pool.limitBytes || 0), 0);
    metric(metrics, '容量限额合计', totalLimit ? bytes(totalLimit) : '按物理容量');
    summary.append(metrics);
    if (!pools.length) summary.append(node('p', '请进入宿主机设置 → 存储池，添加池和目录。'));
  });
  const disks = card(root, '虚拟磁盘分配与性能限制');
  await loadInto(disks, async () => {
    const machines = await api.call('listInstances') || [];
    table(disks, ['主机', '磁盘用途', '路径', '已分配', '物理占用', '最大 IOPS'], machines.flatMap(vm => (vm.disks || []).map(disk => [
      vm.name, disk.role || '待标记', disk.path, bytes(disk.size), bytes(disk.fileSize), disk.maximumIops || '按宿主机配置',
    ])));
  });
}

async function renderMappings(root, api) {
  root.append(actions([button('iKuai 管理', () => api.navigate('router'))]));
  const summary = card(root, '转发资源池');
  const panel = card(root, '主机端口转发');
  const status = node('p', null, 'notice'); panel.append(status);
  const records = node('div'); panel.append(records);
  const machines = await api.call('listInstances') || [];
  const refresh = async () => {
    summary.replaceChildren(node('h2', '转发资源池'));
    records.replaceChildren();
    await loadInto(summary, async () => {
      const data = await api.call('getForwardingInfo');
      const metrics = node('div', null, 'metrics');
      const count = data.forwardStart ? data.forwardEnd-data.forwardStart+1 : 0;
      const known = count && data.routerConfigured && !data.routerError && data.occupiedCount != null;
      const local = data.localCount ?? new Set(data.mappings.filter(row => row.vsockPort).map(row => row.rule.wan_port)).size;
      for (const [label, value] of [['母机地址', data.hostIp || '待配置'], ['显示地址', data.displayAddress || '待配置'], ['TCP / UDP 池', count ? `${data.forwardStart} – ${data.forwardEnd}` : '待配置'], ['vsock 池', data.vsockStart ? `${data.vsockStart} – ${data.vsockEnd}` : '待配置'], ['本机预留', local], ['其他控制器', known ? data.peerCount : '—'], ['外部规则占用', known ? data.externalCount : '—'], ['灾备中', data.mappings.filter(row => row.state === 'rescue').length]]) metric(metrics, label, value);
      summary.append(metrics);
      if (known) capacity(summary, '公网转发池使用率', data.occupiedCount, count, `池内空闲 ${count-data.occupiedCount} 个端口 · 已合并本机登记与 iKuai 规则`, true);
      else summary.append(node('p', '公网转发池 · 等待核对可用端口'));
      capacity(summary, '本机 vsock 固定配对预留', local, data.vsockStart ? data.vsockEnd-data.vsockStart+1 : 0, '按公网端口固定对应母机端口', true);
      summary.append(node('p', data.routerError || (data.routerConfigured ? 'iKuai 已连接' : '请配置 iKuai 连接')));
      table(records, ['实例', '目标 IP', '公网端口', '来宾端口', '协议', '配对母机端口', '状态', ...(api.editing ? ['操作'] : [])], data.mappings.map(row => {
        const vm = machines.find(vm => vm.id === row.instanceId);
        const run = (name, params={}) => operation(api, name, row.instanceId, { id:row.id, ...params }, status, refresh);
        return [vm?.name || row.instanceId, row.rule.lan_addr, row.rule.wan_port, row.rule.lan_port, row.rule.protocol, row.vsockPort || '—', statusPill(row.state),
          ...(api.editing ? [actions(row.state === 'rescue' ? [button('恢复直连', () => run('restoreIkuaiForward'))] : row.state === 'normal' ? [button('启用灾备', () => run('enableGuestForward', { hostPort:row.vsockPort })), confirmed('删除', () => run('deleteMapping'))] : [])] : [])];
      }));
    });
  };
  await refresh();
  if (!api.editing) return;
  const creation = card(root, '添加端口映射');
  const form = node('form', null, 'form-grid');
  const vm = choice(form, '虚拟机', [['', '请选择虚拟机'], ...machines.map(vm => [vm.id,vm.name])]); vm.required=true;
  const nic = choice(form, 'NAT 网卡', []); nic.required=true;
  vm.onchange=()=>{nic.replaceChildren(); for(const item of machines.find(item=>item.id===vm.value)?.nics || []) if(item.role==='nat') nic.append(new Option(`${item.mac} · ${item.switch}`,item.id));};
  const ip = field(form, '来宾 IPv4'); ip.required=true;
  const external = field(form, '公网端口', '', 'number');
  const internal = field(form, '来宾端口', 3389, 'number');
  for(const input of [external,internal]){input.min='1';input.max='65535';input.required=true;}
  const protocol=choice(form,'协议',[['tcp','TCP'],['udp','UDP'],['tcp+udp','TCP + UDP']]);
  const submit=button('添加映射',async()=>{if(!form.reportValidity())return;await operation(api,'applyMapping',vm.value,{attachmentId:nic.value,ip:ip.value.trim(),externalPort:Number(external.value),internalPort:Number(internal.value),protocol:protocol.value},status,refresh);});
  form.onsubmit=event=>{event.preventDefault();void submit.onclick();};
  creation.append(form,submit,node('p','目标 IPv4 使用此网卡经 GuestAgent 应用的 NAT 地址。'));
}

function choice(parent, label, options, value) {
  const wrapper = node('label', null, 'field');
  const select = node('select');
  options.forEach(([key, text]) => select.append(new Option(text, key)));
  if (value != null) select.value = String(value);
  wrapper.append(node('span', label), select);
  parent.append(wrapper);
  return select;
}

function actions(items) {
  const bar = node('div', null, 'toolbar');
  bar.append(...items);
  return bar;
}

function confirmed(text, action) {
  const control = button(text, async () => {
    if (control.dataset.confirm !== 'yes') {
      control.dataset.confirm = 'yes';
      control.textContent = `确认${text}`;
      setTimeout(() => { control.dataset.confirm = ''; control.textContent = text; }, 5000);
      return;
    }
    control.dataset.confirm = '';
    control.textContent = text;
    await action();
  });
  return control;
}

async function operation(api, operation, instanceId, params, status, refresh) {
  if (status.dataset.running) return;
  status.dataset.running = 'yes';
  try {
    const submitted = await api.call('startOperation', { operation, instanceId: String(instanceId || ''), params });
    status.textContent = `任务 ${submitted.taskId} 正在执行…`;
    while (status.isConnected) {
      await new Promise(resolve => setTimeout(resolve, 1500));
      if (!status.isConnected) return;
      const task = await api.call('operationStatus', { taskId: submitted.taskId });
      if (task.state === 'failed') throw Error(task.error || '任务执行失败');
      if (task.state === 'succeeded') {
        status.textContent = `任务 ${submitted.taskId} 已完成`;
        if (refresh) await refresh();
        return;
      }
    }
  } catch (error) { status.textContent = error.message || String(error); }
  finally { delete status.dataset.running; }
}

async function renderProtection(root, api) {
  const snapshot = section === 'snapshot';
  const panel = card(root, snapshot ? '虚拟机快照' : '虚拟机备份');
  await loadInto(panel, async () => {
    const [machines, settings] = await Promise.all([api.call('listInstances'), api.call('settings')]);
    const picker = choice(panel, '虚拟机', [['', '请选择虚拟机'], ...(machines || []).map(vm => [vm.id, `${vm.name} · ${states[vm.state] || vm.state}`])]);
    const form = node('form', null, 'form-grid');
    let name, consistency;
    if (snapshot) {
      name = field(form, '快照名称', ''); name.maxLength = 96; name.required = true;
      consistency = choice(form, '一致性', settings.platform==='pve'?[['standard','标准快照']]:[['application', '应用一致性'], ['standard', '标准快照']], settings.snapshotConsistency || 'application');
    } else {
      panel.append(node('p', `备份目录 ${settings.backupRoot || '待配置'} · 创建冷备份前请关闭虚拟机并合并快照。`));
    }
    const status = node('p', null, 'notice'); status.setAttribute('role', 'status');
    const records = node('div');
    const refresh = async () => {
      records.replaceChildren();
      if (!picker.value) return;
      const selected = picker.value;
      await loadInto(records, async () => {
        const rows = await api.call(snapshot ? 'listSnapshots' : 'listBackups', { instanceId: selected }) || [];
        if (picker.value !== selected) return;
        table(records, ['名称 / ID', '创建时间', '校验状态', ...(api.editing ? ['操作'] : [])], rows.map(row => {
          const run = (operationName, params = {}) => operation(api, operationName, selected, { id: row.id, ...params }, status, refresh);
          const controls = [];
          if (String(row.id) !== '0') {
            if (snapshot) controls.push(confirmed('还原', () => run('restoreSnapshot')));
            else {
              controls.push(button('校验', () => run('verifyBackup')));
              const volumes = Object.keys(row.volumes || {});
              if (volumes.length) {
                const volume = choice(node('div'), '还原磁盘', volumes.map(id => [id, `${id} · ${row.volumes[id]}`]));
                controls.push(volume, confirmed('还原选定磁盘', () => run('restoreBackup', { volumeId: volume.value })));
              }
            }
            controls.push(confirmed('删除', () => run(snapshot ? 'deleteSnapshot' : 'deleteBackup')));
          }
          return [row.name || row.id, new Date(row.created || row.at).toLocaleString(), snapshot ? (settings.platform==='pve'?'PVE 快照':'Hyper-V 检查点') : row.verifiedAt ? new Date(row.verifiedAt).toLocaleString() : '待校验', ...(api.editing ? [actions(controls)] : [])];
        }));
      });
    };
    picker.onchange = refresh;
    const create = button(snapshot ? '创建快照' : '创建备份', async () => {
      if (!picker.value) { status.textContent = '请先选择虚拟机'; return; }
      if (!form.reportValidity()) return;
      await operation(api, snapshot ? 'createSnapshot' : 'createBackup', picker.value, snapshot ? { name: name.value.trim(), consistency: consistency.value } : {}, status, refresh);
    });
    form.onsubmit = event => { event.preventDefault(); void create.onclick(); };
    if (api.editing) panel.append(form, actions([create]));
    panel.append(status, records);
    if (machines?.length) { picker.value=String(machines[0].id); await refresh(); }
  });
}

async function hostSettings(root, api) {
  const value = await api.call('readPageSettings');
  const sections = [['host', '宿主机资源限额']];
  if (value.platform !== 'pve' || value.networkEditable) sections.push(['network', '线路与地址池']);
  sections.push(['storage','存储池'],['port-mapping','端口映射与网络灾备'],['media','ISO 与系统模板']);
  if (value.platform !== 'pve') sections.push(['backup','备份']);
  sections.push(['snapshot','快照']);
  for (const [key, title] of sections) {
    const group = node('details');
    group.open = key === 'host';
    group.append(node('summary', title));
    root.append(group);
    await renderSettings(group, {call(name, input) {
      if (name === 'settings') return api.call('readPageSettings');
      return name === 'saveSettings' ? api.call('savePageSection', {section:key, values:input}) : api.call(name,input);
    }}, key, value);
  }
}

function quotaFields(form, value, api) {
  const grid = node('div', null, 'form-grid');
  const usage = node('div', null, 'metrics');
  form.append(usage, grid);
  const instances = field(grid, '最大实例数', value.instances, 'number');
  const cpu = field(grid, '最大分配核心数', value.cpu, 'number');
  const gib = 1073741824;
  const memory = field(grid, '最大分配内存（GiB）', value.memoryBytes ? Number(value.memoryBytes) / gib : '', 'number');
  memory.step = 'any';
  const initialMemory = memory.value;
  instances.placeholder = '不限制台数';
  cpu.placeholder = '按逻辑核心数';
  memory.placeholder = '按物理内存';
  form.append(node('small', '开通时，留空按输入框提示使用默认值；填 0 表示该项上限为 0。已关机的虚拟机也计入分配量。降低限额不会关停现有实例。'));
  let revision = 0;
  async function refresh() {
    const current = ++revision;
    try {
      const data = await api.call('capacity');
      if (current !== revision) return;
      usage.replaceChildren();
      for (const [label, row, unit] of [['实例', data.instances, '台'], ['CPU', data.cpu, '核'], ['内存', data.memoryBytes, 'GiB']]) {
        const format = n => unit === 'GiB' ? (n / gib).toLocaleString('zh-CN', {maximumFractionDigits:2}) + ' GiB' : n + ' ' + unit;
        const box = node('div', null, 'metric');
        box.append(node('span', label + (row.physical == null ? '' : ' · 物理 ' + format(row.physical))),
          node('strong', '已分配 ' + format(row.allocated)),
          node('small', row.effectiveLimit == null ? '未设上限' : '当前上限 ' + format(row.effectiveLimit)));
        usage.append(box);
      }
    } catch (error) {
      if (current === revision) usage.replaceChildren(node('span', '用量读取失败：' + error.message), button('重试', refresh));
    }
  }
  void refresh();
  return { refresh, read() {
    let memoryBytes = value.memoryBytes || '';
    if (memory.value !== initialMemory) {
      const size = Math.round(memory.valueAsNumber * gib);
      if (memory.value && (!Number.isSafeInteger(size) || (size === 0 && memory.valueAsNumber > 0))) throw new Error('内存数值超出可用范围');
      memoryBytes = memory.value ? String(size) : '';
    }
    return {instances: instances.value, cpu: cpu.value, memoryBytes};
  }};
}

function pveProvisionSettings(form, value) {
  const panel = card(form, '实例开通');
  const provision = value.provision || {};
  const grid = node('div', null, 'form-grid');
  panel.append(grid);
  const first = field(grid, '起始 VMID', provision.first, 'number');
  const last = field(grid, '结束 VMID', provision.last, 'number');
  for (const input of [first, last]) { input.min = '100'; input.max = '999999999'; input.required = Boolean(value.provision); }
  const models = ['kvm64', 'x86-64-v2', 'x86-64-v2-AES', 'x86-64-v3', 'x86-64-v4', 'host'];
  const cpu = choice(grid, 'CPU 型号', [['','默认'], ...models.map(m => [m,m])], provision.cpuModel || '');
  panel.append(node('p', '开通需要 VMID 范围和 QCOW2 模板目录。系统盘和数据盘按用途分配，备份也在下方配置。磁盘快照跟随原盘，快照池用于内存状态。'));
  return () => ({first:Number(first.value), last:Number(last.value), cpuModel:cpu.value});
}

function pvePortSettings(form, value, api) {
  const current = value.forwarding || {};
  const panel = card(form, 'NAT 网桥');
  const bridges = (value.networks || []).filter(n => n.role !== 'nat').map(n => [n.switch,n.switch]);
  if (current.bridge && !bridges.some(([id]) => id === current.bridge)) bridges.push([current.bridge,current.bridge]);
  const bridge = choice(panel, '网桥', bridges, current.bridge);
  bridge.disabled = Boolean(current.bridge);
  bridge.required = true;
  const natPool = field(panel, '默认 NAT 地址池（CIDR）', current.natPool);
  natPool.required = true;
  panel.append(node('p', '线路已配置地址池时，优先使用线路设置。已绑定的网桥不能在线更换。'));
  const readPorts = portSettings(form, {...value, ...current}, api);
  return () => ({...readPorts(), bridge: bridge.value, natPool: natPool.value.trim()});
}

const mediaTypes = [['windows','Windows'],['linux','Linux'],['debian','Debian'],['ubuntu','Ubuntu'],['centos','CentOS'],['almalinux','AlmaLinux'],['rocky','Rocky Linux'],['other','其他系统 / 工具']];
const mediaStates = {ready:'已识别', missing:'无 meta', incomplete:'待补录', invalid:'文件异常', duplicate:'指纹重复'};
const lines = input => input.value.split('\n').map(line => line.trim()).filter(Boolean);

function editMeta(container, file, api, refresh) {
  const edit = node('form');
  edit.style.cssText = 'display:grid;gap:14px';
  container.replaceChildren(edit);
  const panel = card(edit, (file.relativePath || file.name) + '.meta.json');
  panel.append(node('p', file.root), node('p','同一系统跨节点复用指纹符。改显示名保留编号，改指纹符会改变镜像身份。'));
  const grid = node('div',null,'form-grid');
  panel.append(grid);
  const display = field(grid, '显示名称', file.displayName);
  const os = choice(grid, '系统类型', [['','请选择'], ...mediaTypes], file.osType || file.guestOs || '');
  const fingerprint = field(grid, '指纹符', file.systemId);
  fingerprint.placeholder = 'WIN11-ac1bf6';
  for (const control of [display,os,fingerprint]) control.required = true;
  let generation, size;
  if (file.kind === 'image') {
    generation = choice(grid,'启动代数',[['','请选择'],['1','一代 · BIOS'],['2','二代 · UEFI']],file.generation || '');
    size = field(grid,'虚拟磁盘容量（GiB）',file.virtualSize ? file.virtualSize / 1073741824 : '', 'number');
    generation.required = size.required = true;
    size.step = 'any';
    size.min = String(1 / 1073741824);
  }
  const tags = field(panel, '标签（可选，每行一个）', (file.tags || []).join('\n'), 'textarea');
  const result = node('p');
  result.setAttribute('role','status');
  const controls = node('div',null,'toolbar');
  const save = node('button','保存 meta','primary');
  save.type = 'button';
  const cancel = button('取消', () => container.replaceChildren());
  controls.append(save,cancel);
  edit.append(controls,result);
  // The plugin iframe permits scripts but deliberately forbids native forms.
  edit.onsubmit = e => e.preventDefault();
  save.onclick = async () => {
    if (save.disabled || !edit.reportValidity()) return;
    save.disabled = cancel.disabled = true;
    result.textContent = '正在写入…';
    try {
      await api.call('saveMediaMeta', {
        ref:file.ref, version:file.version, displayName:display.value.trim(), systemId:fingerprint.value.trim(),
        guestOs:['windows','other'].includes(os.value) ? os.value : 'linux', osType:os.value,
        generation:generation ? Number(generation.value) : 0,
        virtualSize:size ? Math.round(Number(size.value) * 1073741824) : 0, tags:lines(tags),
      });
      await refresh('已保存 ' + file.name + '.meta.json');
    } catch (error) { result.textContent = error.message; }
    finally { save.disabled = cancel.disabled = false; }
  };
  display.focus();
}

function mediaSettings(form, value, api) {
  const pve = value.platform === 'pve';
  const panel = card(form, '镜像目录');
  const paths = field(panel, pve ? 'QCOW2 模板目录（每行一个）' : '目录（每行一个）',
    ((pve ? value.templateRoots : value.mediaRoots) || []).join('\n'), 'textarea');
  const isoStores = new Map(Object.entries(value.iso || {}).map(([id,path]) => [path,id]));
  for (const store of value.stores || []) {
    if (store.content && !store.content.split(',').includes('iso')) continue;
    const path = store.path.replace(/\/+$/, '') + '/template/iso';
    if (!isoStores.has(path)) isoStores.set(path,store.name);
  }
  const discs = pve && field(panel,'ISO 目录（每行一个）',Object.values(value.iso || {}).join('\n'),'textarea');
  if (discs) discs.placeholder = '/var/lib/vz/template/iso';
  panel.append(node('p','每个镜像只读取同目录的完整文件名加 .meta.json。缺失、无效或指纹重复的镜像不可用于开通或重装。'));
  const list = node('div');
  list.style.cssText = 'display:grid;gap:18px;margin-top:18px';
  form.after(list);
  const refresh = async message => {
    list.replaceChildren();
    if (message) list.append(node('p',message));
    await loadInto(list, async () => {
      const files = await api.call('listMediaMeta') || [];
      for (const [kind,title] of [['image',pve ? '系统模板 · QCOW2' : '系统模板 · VHD / VHDX'], ['iso','安装光盘 · ISO']]) {
        const box = card(list,title);
        const editor = node('div');
        table(box,['文件','显示名称','系统类型','指纹符','状态','操作'],files.filter(x => x.kind === kind).map(x => {
          const name = node('span',x.relativePath || x.name);
          name.title = x.root || '';
          const action = button(x.status === 'ready' ? '编辑 meta' : '补录 meta', () => editMeta(editor,x,api,refresh));
          action.disabled = !x.version;
          const type = mediaTypes.find(([id]) => id === (x.osType || x.guestOs));
          return [name,x.displayName || '—',type?.[1] || '—',x.systemId || '—',[mediaStates[x.status],x.reason].filter(Boolean), action];
        }));
        box.append(editor);
      }
    });
  };
  const read = () => {
    if (!pve) return {mediaRoots:lines(paths)};
    const iso = {};
    for (const path of lines(discs)) {
      const store = isoStores.get(path);
      if (!store) throw new Error('请填写已注册 PVE 目录存储的 template/iso 路径：' + path);
      iso[store] = path;
    }
    return {templateRoots:lines(paths),iso};
  };
  return {read, refresh};
}

async function renderSettings(root, api, sectionKey = section, current) {
  const section = sectionKey;
  const value = current || await api.call('settings');
  const form = node('form');
  form.style.cssText = 'display:grid;gap:18px';
  root.append(form);
  let read;
  let refresh;
  const pve = value.platform === 'pve';
  if (section === 'host') {
    ({read, refresh} = quotaFields(form, value, api));
  }
  if (section === 'port-mapping') read = pve ? pvePortSettings(form, value, api) : portSettings(form, value, api);
  if (section === 'storage') {
    read = storageSettings(form, value, api);
    if (!pve) refresh = async () => {
      try { read.showDraining((await api.call('settings')).drainingPaths); }
      catch { status.textContent = '设置已保存，重新打开页面可查看存量目录。'; }
    };
  }
  if (section === 'network') read = networkSettings(form, value);
  if (section === 'snapshot') {
    const panel = card(form, '快照默认设置');
    if (pve) {
      const vmState = field(panel, '运行时保存内存状态', value.snapshotVMState, 'checkbox');
      panel.append(node('p', '仅在虚拟机运行时生效。保存内存会增加快照耗时和空间占用。'));
      read = () => ({snapshotVMState: vmState.checked});
    } else {
      const consistency = choice(panel, '默认一致性', [['application', '应用一致性'], ['standard', '标准快照']], value.snapshotConsistency || 'application');
      read = () => ({ snapshotConsistency: consistency.value });
    }
  }
  if (section === 'media') {
    ({read, refresh} = mediaSettings(form, value, api));
    void refresh();
  }
  if (['lifecycle', 'provisioning', 'guestagent', 'web-site'].includes(section)) {
    form.remove();
    root.append(node('p', '通过面板管理每台虚拟机的配置。'));
    return;
  }
  if (section === 'backup') {
    const panel = card(form, '备份存放位置');
    const path = field(panel, '母机备份目录', value.backupRoot);
    read = () => ({ backupRoot: path.value.trim() });
  }
  const status = node('p');
  status.setAttribute('role', 'status');
  const save = node('button', section === 'host' ? '保存资源限额' : section === 'media' ? '保存目录' : '保存设置', 'primary');
  save.type = 'submit';
  save.style.justifySelf = 'start';
  form.append(save, status);
  const persist = async () => {
    if (!form.reportValidity()) return;
    save.disabled = true;
    status.textContent = '正在保存…';
    try {
      await api.call('saveSettings', read());
      status.textContent = '设置已保存并应用';
      if (refresh) await refresh();
      form.querySelectorAll('input[type=password]').forEach(input => { input.value = ''; });
    } catch (error) { status.textContent = error.message; }
    finally { save.disabled = false; }
  }; save.type="button";save.onclick=persist;form.onsubmit=e=>{e.preventDefault();void persist()};
}

function portSettings(form, value, api) {
  const connection = card(form, 'iKuai 连接');
  const grid = node('div', null, 'form-grid');
  connection.append(grid);
  const url = field(grid, 'iKuai 地址', value.router?.url, 'url');
  const username = field(grid, '账号', value.router?.username);
  const password = field(grid, value.hasPassword ? '密码（留空继续使用已保存密码）' : '密码', '', 'password');
  password.autocomplete = 'new-password';
  const fingerprint = field(grid, 'TLS 证书 SHA-256 指纹', value.router?.tlsFingerprint);
  const message = node('p');
  const routerValues = () => ({
    router: { url: url.value.trim(), username: username.value.trim(), tlsFingerprint: fingerprint.value.trim() },
    routerPassword: password.value,
  });
  const test = button('测试登录', async () => {
    test.disabled = true;
    try { await api.call('testRouter', routerValues()); message.textContent = '登录成功'; }
    catch (error) { message.textContent = error.message; }
    finally { test.disabled = false; }
  });
  connection.append(test, message);
  const ports = card(form, '转发地址和端口范围');
  const fields = node('div', null, 'form-grid');
  ports.append(fields);
  const controls = {};
  for (const [key, label, type] of [
    ['rescueIp', '母机转发 IP'], ['forwardAddress', '转发显示地址'], ['natInterface', 'iKuai WAN 接口'],
    ['forwardPortStart', 'TCP / UDP 起始端口', 'number'], ['forwardPortEnd', 'TCP / UDP 结束端口', 'number'],
    ['vsockPortStart', 'vsock 起始端口', 'number'], ['vsockPortEnd', 'vsock 结束端口', 'number'],
  ]) {
    controls[key] = field(fields, label, value[key], type);
    if (type === 'number') controls[key].max = '65535';
  }
  const remoteOnly = field(ports, 'vsock 仅转发远程访问端口', value.vsockRemoteOnly, 'checkbox');
  ports.append(node('p', '两组端口范围数量保持一致，按端口偏移固定配对。'));
  return () => ({
    ...routerValues(),
    ...Object.fromEntries(Object.entries(controls).map(([key, control]) => [key, control.type === 'number' ? Number(control.value) : control.value.trim()])),
    vsockRemoteOnly: remoteOnly.checked,
  });
}

function storageSettings(form, value, api) {
  const provision = value.platform === 'pve' ? pveProvisionSettings(form, value) : null;
  const panel = card(form, '存储池目录与限额');
  panel.append(node('p', (provision ? '' : '优先使用能容纳磁盘的固态盘。') + '同类目录优先选可分配空间最大的，空间相同时选已分配容量较少的。未配置数据盘池时，数据盘跟随系统盘；已配置但空间不足时，开通会失败。'));
  const draining = node('div', null, 'pool-directory-list');
  if (!provision) {
    panel.append(node('small', '移除仍有实例的目录或池后，只保留已有磁盘。最后一台实例及其磁盘删除后，目录自动从列表消失。'), draining);
  }
  const rows = node('div');
  rows.style.cssText = 'display:grid;gap:16px';
  panel.append(rows);
  let nextID = (value.storagePools || []).reduce((maximum,pool)=>BigInt(pool.id)>maximum ? BigInt(pool.id) : maximum,0n)+1n;
  function showDraining(paths) {
    draining.replaceChildren();
    for (const row of paths || []) {
      if (BigInt(row.poolId) >= nextID) nextID = BigInt(row.poolId) + 1n;
      draining.append(node('p', `${row.poolName} · ${row.path}（不再新加） · ${row.instances} 台`));
    }
    draining.hidden = !draining.childElementCount;
  }
  showDraining(value.drainingPaths);
  function add(pool) {
    const editor = node('div', null, 'pool-editor');
    const grid = node('div', null, 'form-grid');
    editor.append(grid);
    const kind = choice(grid, '存储用途', [['', '通用'], ['backup', '备份'], ['snapshot', '快照'], ['system', '系统盘'], ['data', '数据盘']], pool.kind || '');
    const name = field(grid, '存储池名称', pool.name);
    name.required = true;
    const limit = field(grid, '容量限额（GiB，0 按物理容量）', Number(pool.limitBytes || 0) / 1073741824, 'number');
    limit.step = 'any';
    const reserve = field(grid, '预留空间（GiB）', Number(pool.reserveBytes || 0) / 1073741824, 'number');
    reserve.step = 'any';
    const paths = field(editor, '目录（每行一个，可配置多个）', (pool.locations || []).join('\n'), 'textarea');
    paths.required = true;
    if (provision) paths.placeholder = '填写 PVE 目录存储的绝对路径';
    editor.append(button('移除此池', () => editor.remove()));
    editor.read = () => ({
      ...pool, kind: kind.value, name: name.value.trim(), locations: paths.value.split('\n').map(path => path.trim()).filter(Boolean),
      limitBytes: Math.round(Number(limit.value) * 1073741824), reserveBytes: Math.round(Number(reserve.value) * 1073741824),
    });
    rows.append(editor);
  }
  (value.storagePools || []).forEach(add);
  const tools = node('div', null, 'toolbar');
  for (const [kind, label] of [['backup', '备份'], ['snapshot', '快照'], ['system', '系统盘'], ['data', '数据盘']]) {
    tools.append(button(`添加${label}池`, () => add({ id: String(nextID++), kind, name: label, locations: [] })));
  }
  panel.append(tools);
  if (provision) return () => ({...provision(),storagePools:Array.from(rows.children, row => row.read())});
  const scan = card(form, '扫描宿主机磁盘');
  scan.append(node('p', '从现有磁盘目录中选择存储位置。扫描会返回卷容量和已识别目录。'));
  const scanResults = node('div', null, 'pool-scan-list');
  scan.append(button('扫描磁盘', async event => {
    const control = event.currentTarget;
    control.disabled = true;
    scanResults.replaceChildren(node('p', '正在扫描…'));
    try {
      const discovered = await api.call('discoverStorage', { refresh: true }) || [];
      const volumes = Array.isArray(discovered) ? discovered : [discovered];
      scanResults.replaceChildren();
      for (const volume of volumes) {
        const heading = node('strong', `${volume.path} · ${volume.label || '本地卷'} · ${bytes(volume.size)}，剩余 ${bytes(volume.free)}`);
        scanResults.append(heading);
        const directories = Array.isArray(volume.directories) ? volume.directories : volume.directories ? [volume.directories] : [];
        for (const directory of directories) {
          const row = node('div', null, 'pool-scan-row');
          const pool = (rows.children ? [...rows.children].map(item => item.read()) : []).find(item => item.kind === directory.kind);
          const label = ({ backup: '备份', snapshot: '快照', system: '系统盘', data: '数据盘' })[directory.kind] || directory.kind;
          row.append(node('span', `${label} · ${directory.path}`));
          const addPath = button(pool?.locations.includes(directory.path) ? '已添加' : `加入${label}池`, () => {
            if (pool?.locations.includes(directory.path)) return;
            if (pool) {
              const editor = [...rows.children].find(item => String(item.read().id) === String(pool.id));
              const paths = editor?.querySelector('textarea');
              if (paths) paths.value = [...new Set([...paths.value.split('\n').map(path => path.trim()).filter(Boolean), directory.path])].join('\n');
            } else {
              add({ id: String(nextID++), kind: directory.kind, name: label, locations: [directory.path] });
            }
            addPath.textContent = '已添加';
            addPath.disabled = true;
          });
          addPath.disabled = pool?.locations.includes(directory.path) || false;
          row.append(addPath);
          scanResults.append(row);
        }
      }
      if (!volumes.length) scanResults.append(node('p', '未发现可用磁盘卷。'));
    } catch (error) {
      scanResults.replaceChildren(node('p', error.message, 'notice'));
    } finally {
      control.disabled = false;
    }
  }), scanResults);
  const read = () => ({ storagePools: [...rows.children].map(row => row.read()) });
  read.showDraining = showDraining;
  return read;
}

function networkSettings(form, value) {
  const panel = card(form, '线路与 IP 池');
  const rows = node('div');
  rows.style.cssText = 'display:grid;gap:16px';
  panel.append(rows);
  let nextID = (value.networks || []).reduce((maximum,network)=>BigInt(network.id)>maximum ? BigInt(network.id) : maximum,0n)+1n;
  function add(network) {
    const editor = node('div', null, 'pool-editor');
    const grid = node('div', null, 'form-grid');
    editor.append(grid);
    const name = field(grid, '线路名称', network.name);
    const sw = field(grid, '虚拟交换机', network.switch);
    name.required = sw.required = true;
    const role = node('select');
    role.setAttribute('aria-label', '线路用途');
    for (const [key, label] of [['nat', 'NAT'], ['public', '公网'], ['vpc', 'VPC']]) role.append(new Option(label, key));
    role.value = network.role || 'nat';
    const label = node('label', '线路用途', 'field');
    label.append(role);
    grid.append(label);
    const source = choice(grid, 'IP 来源', [['line', '继承上游线路'], ['custom', '自定义 CIDR']], network.ipSource || (network.natPool ? 'custom' : 'line'));
    const pool = field(grid, 'NAT 地址池（CIDR）', network.natPool);
    const gateway = field(grid, '网关（默认首个可用地址）', network.gateway);
    const sync = () => {
      source.parentElement.hidden = role.value !== 'nat';
      pool.parentElement.hidden = gateway.parentElement.hidden = role.value !== 'nat' || source.value !== 'custom';
      pool.required = !pool.parentElement.hidden;
    };
    role.onchange = source.onchange = sync;
    sync();
    if (value.platform === 'pve') name.disabled = sw.disabled = role.disabled = true;
    else editor.append(button('移除线路', () => editor.remove()));
    editor.read = () => ({ ...network, name: name.value.trim(), switch: sw.value.trim(), role: role.value, ipSource: role.value === 'nat' ? source.value : '', natPool: pool.required ? pool.value.trim() : '', gateway: pool.required ? gateway.value.trim() : '' });
    rows.append(editor);
  }
  (value.networks || []).forEach(add);
  if (value.platform !== 'pve') panel.append(button('添加线路', () => add({ id: String(nextID++) })));
  return () => ({ networks: [...rows.children].map(row => row.read()) });
}

async function renderMachines(root, api) {
  const panel = card(root, '虚拟机资源与电源');
  const status = node('p', null, 'notice'); panel.append(status);
  const listing = node('div'); panel.append(listing);
  const refresh = async () => {
    listing.replaceChildren();
    await loadInto(listing, async () => {
      const machines = await api.call('listInstances') || [];
      table(listing, ['虚拟机', '状态', 'CPU', '内存', 'IP 地址', '电源'], machines.map(vm => [
        vm.name, statusPill(vm.state), `${vm.cpu} 核`, bytes(vm.memory), (vm.nics || []).flatMap(nic => nic.addresses || []),
        ...(api.editing ? [actions([button('开机', () => operation(api, 'powerInstance', vm.id, { action: 'start' }, status, refresh)), confirmed('关机', () => operation(api, 'powerInstance', vm.id, { action: 'shutdown' }, status, refresh)), confirmed('重启', () => operation(api, 'powerInstance', vm.id, { action: 'reboot' }, status, refresh))])] : []),
      ]));
    });
  };
  await refresh();
}

async function renderProvisioning(root, api) {
  if (!api.editing) {
    const panel=card(root,'控制器开通的实例');
    return loadInto(panel, async()=>{
      const records=(await api.call('listRecords') || []).filter(row=>row.state!=='deleted');
      table(panel,['实例','状态','CPU','内存'],records.map(vm=>[vm.name,statusPill(vm.state),vm.cpu || '—',bytes(vm.memoryBytes || vm.memory)]));
    });
  }
  const panel = card(root, '创建虚拟机');
  await loadInto(panel, async () => {
    const [value, catalog] = await Promise.all([api.call('settings'), api.call('listMedia')]);
    const form = node('form', null, 'form-grid');
    const name = field(form, '名称'); name.required = true; name.maxLength = 80;
    const cpu = field(form, 'CPU 核心', 2, 'number'); cpu.min = '1'; cpu.required = true;
    const memory = field(form, '内存（GiB）', 2, 'number'); memory.min = '1'; memory.required = true;
    const system = field(form, '系统盘（GiB）', 40, 'number'); system.min = '1'; system.required = true;
    const data = field(form, '数据盘（GiB）', 0, 'number');
    const template = choice(form, value.platform==='pve'?'系统模板（QCOW2）':'系统模板（VHD / VHDX）', [['', '创建空白系统盘'], ...(catalog.items || []).filter(item => item.kind === 'image' && item.id).map(item => [item.id, `${item.displayName || item.name} · ${bytes(item.size)}`])]);
    const pool = choice(form, '系统盘存储池', (value.storagePools || []).filter(pool => !pool.kind || pool.kind === 'system').map(pool => [pool.id, pool.name])); pool.required = true;
    const network = choice(form, '网络', [['0', '暂不添加网卡'], ...(value.networks || []).map(item => [item.id, item.name])]);
    const generation = choice(form, value.platform==='pve'?'固件':'Hyper-V 代数', value.platform==='pve' ? [['1','SeaBIOS'],['2','UEFI']] : [['2', '第二代'], ['1', '第一代']]);
    const os = choice(form, '来宾系统', [['linux', 'Linux'], ['windows', 'Windows']]);
    const updateTemplates=()=>{template.replaceChildren(new Option('创建空白系统盘','')); for(const item of catalog.items||[])if(item.kind==='image'&&item.id&&item.guestOs===os.value)template.add(new Option((item.displayName || item.name)+' · '+bytes(item.size),item.id));};const applyTemplate=()=>{const item=(catalog.items||[]).find(i=>String(i.id)===template.value);generation.disabled=!!item?.generation;if(item?.generation)generation.value=String(item.generation);system.min=String(Math.max(1,Math.ceil((item?.virtualSize||0)/1073741824)));system.value=String(Math.max(Number(system.value),Number(system.min)))};os.onchange=()=>{updateTemplates();applyTemplate()};template.onchange=applyTemplate;updateTemplates();
    const start=choice(form,'创建后电源状态',[['on','立即开机'],['off','保持关机']]);
    const status = node('p', null, 'notice'); status.setAttribute('role', 'status');
    const create = node('button', '创建虚拟机', 'primary'); create.type = 'button';
    const submit = async () => {
      if (!form.reportValidity()) return;
      create.disabled = true;
      try { await operation(api, 'createInstance', '', { name: name.value.trim(), cpu: Number(cpu.value), memoryBytes: Number(memory.value)*1073741824, systemBytes: Number(system.value)*1073741824, dataBytes: Number(data.value)*1073741824, generation: Number(generation.value), guestOs: os.value, storagePoolId: pool.value, mediaId: template.value || undefined, networkId: network.value, start: start.value==='on' }, status,refreshRecords); }
      finally { create.disabled = false; }
    };
    panel.append(form, create, status);
    create.onclick=submit;form.onsubmit=e=>{e.preventDefault();void submit()};
    const removal=card(root,'控制器开通的实例');const list=node('div');removal.append(list);
    async function refreshRecords(){const records=await api.call('listRecords')||[];list.replaceChildren();table(list,['实例','状态','操作'],records.filter(vm=>vm.state!=='deleted').map(vm=>[vm.name,statusPill(vm.state),confirmed('关机并删除实例及所属磁盘',()=>operation(api,'deleteInstance',vm.id,{deleteStorage:true,force:true},status,refreshRecords))]));}
    await refreshRecords();
  });
}

async function renderMedia(root, api) {
  const panel = card(root, '镜像目录');
  await loadInto(panel, async () => {
    const catalog = await api.call('listMedia');
    for(const [kind,title] of [['image',typeof pveMode==='undefined'?'系统模板 · VHD / VHDX':'系统模板 · QCOW2'],['iso','安装光盘 · ISO']])table(card(panel,title), ['镜像','系统归属','大小','更新时间'], (catalog.items||[]).filter(x=>x.kind===kind).map(item=>[item.displayName || item.name,item.osType || item.guestOs||'待指定',bytes(item.size),new Date(item.modifiedAt).toLocaleString()]));
    if (!api.editing) return;
    const machines = await api.call('listInstances') || [];
    const form = node('div', null, 'form-grid');
    const picker = choice(form, '虚拟机', machines.map(vm => [vm.id, vm.name]));
    const media = choice(form, '光盘镜像', [['', '弹出光盘'], ...(catalog.items || []).filter(item => item.kind === 'iso' && item.id).map(item => [item.id, item.displayName || item.name])]);
    const status = node('p', null, 'notice');
    panel.append(form, button('应用光盘挂载', () => operation(api, 'setMountedMedia', picker.value, media.value ? { mediaId: media.value } : {}, status)), status);
  });
}

// Leave one of the four frame slots free for interactive requests.
async function mapMachines(machines, read) {
  const result = new Array(machines.length);
  let cursor = 0;
  await Promise.all(Array.from({length: Math.min(3, machines.length)}, async () => {
    while (cursor < machines.length) {
      const index = cursor++;
      result[index] = await read(machines[index]);
    }
  }));
  return result;
}

async function renderAgents(root, api) {
  const panel = card(root, '来宾 Agent 与环境');
  await loadInto(panel, async () => {
    const machines = await api.call('listInstances') || [];
    const summary = node('p', `正在读取 ${machines.length} 台虚拟机`);
    panel.append(summary);
    const records = new Map();
    const rows = await mapMachines(machines, async vm => {
      try {
        const guest = await api.call('getGuestStatus', { instanceId: vm.id });
        records.set(String(vm.id), guest);
        const env = guest.environment || {};
        return [vm.name, statusPill(guest.state), [env.distribution || env.os, env.osVersion].filter(Boolean).join(' '), env.hostname || '—', env.agentVersion || '—', env.transport || '—', env.privilege || '—', button('详情', () => show(vm))];
      } catch (error) {
        return [vm.name, '读取失败', '—', '—', '—', '—', error.message, '—'];
      }
    });
    const online = [...records.values()].filter(g => g.state === 'online').length;
    summary.textContent = `共 ${machines.length} 台 · 在线 ${online} · 其他状态 ${records.size - online} · 读取失败 ${machines.length - records.size}`;
    const listing = node('div', null, 'guest-list');
    table(listing, ['虚拟机', '连接', '系统', '主机名', 'Agent 版本', '通信', '权限', '信息'], rows);
    panel.append(listing);
    const detail = node('div',null,'guest-detail');
    panel.append(detail);
    async function show(vm) {
      detail.replaceChildren(node('h2', vm.name));
      const guest = records.get(String(vm.id)) || await api.call('getGuestStatus', { instanceId: vm.id });
      const env = guest.environment || {};
      table(detail,['架构','最近上报','能力'],[[env.arch,guest.lastSeenAt ? new Date(guest.lastSeenAt).toLocaleString() : '—',env.capabilities || []]]);
      for (const [i,row] of [...listing.querySelectorAll('tbody tr')].entries()) row.setAttribute('aria-selected',String(String(machines[i].id) === String(vm.id)));
    }
    const first = machines.find(vm => records.has(String(vm.id)));
    if (first) await show(first);
  });
}

async function renderWeb(root, api) {
  const ports = row => row.httpsHostPort ? [`HTTP :80 / HTTPS :443`, `${row.hostPort} / ${row.httpsHostPort}`] : [row.guestPort, row.hostPort];
  if (!api.editing) {
    const panel=card(root,'网站与 TCP 转发');
    return loadInto(panel,async()=>{
      const machines=await api.call('listInstances') || [];
      const groups=await mapMachines(machines,async vm=>(await api.call('listWebForwards',{instanceId:vm.id}) || []).map(row=>[vm.name,row.domain || row.name,...ports(row),statusPill(row.lastError ? 'drifted' : 'normal'),row.lastError || '—']));
      table(panel,['虚拟机','域名 / 服务','来宾端口','母机端口','状态','详情'],groups.flat());
    });
  }
  const panel = card(root, '网站与 TCP 转发');
  panel.append(node('p', '多个域名可共享入口。HTTP 按 Host 路由，传递客户端 IP；HTTPS 按 SNI 透传，证书由虚拟机提供。'));
  await loadInto(panel, async () => {
    const machines = await api.call('listInstances') || [];
    const form = node('form', null, 'form-grid');
    const picker = choice(form, '虚拟机', [['', '请选择虚拟机'], ...machines.map(vm => [vm.id, vm.name])]); picker.required = true;
    const name = field(form, '网站域名 / TCP 服务名称'); name.required = true; name.maxLength = 253;
    const mode = choice(form, '转发方式', [['web', '网站 · HTTP 80 + HTTPS 443'], ['tcp', '自定义 TCP 端口']]);
    const legacyPair = new Option('双端口直连 · 80 + 443', 'pair');
    const guestPort = field(form, '来宾 TCP 端口', 80, 'number');
    const hostPort = field(form, '母机端口 → HTTP / TCP', 80, 'number');
    const https = field(form, '母机端口 → HTTPS 443', 443, 'number');
    const sync = () => {
      const dual = mode.value !== 'tcp';
      name.placeholder = mode.value === 'web' ? 'www.example.com' : '服务名称';
      guestPort.disabled = dual;
      if (dual) guestPort.value = '80';
      https.disabled = !dual;
      https.setCustomValidity(dual && Number(https.value) === Number(hostPort.value) ? '请选择两个不同的端口' : '');
    };
    mode.onchange = hostPort.oninput = https.oninput = sync;
    sync();
    [guestPort, hostPort, https].forEach(input => { input.required = true; input.min = '1'; input.max = '65535'; });
    const status = node('p', null, 'notice');
    status.setAttribute('role', 'status');
    const records = node('div');
    let editing;
    const cancel = button('取消编辑', () => edit());
    function edit(row) {
      editing = row;
      const paired = row?.httpsHostPort && !row.domain;
      if (paired) mode.append(legacyPair);
      else legacyPair.remove();
      mode.value = paired ? 'pair' : row && !row.domain ? 'tcp' : 'web';
      name.value = row?.domain || row?.name || '';
      guestPort.value = row?.guestPort || 80;
      hostPort.value = row?.hostPort || 80;
      https.value = row?.httpsHostPort || 443;
      sync();
      cancel.hidden = !row;
      submit.textContent = row ? '保存修改' : '添加转发';
      if (row) name.focus();
    }
    const refresh = async () => {
      records.replaceChildren();
      if (!picker.value) return;
      await loadInto(records, async () => {
        const selected = picker.value;
        const rows = await api.call('listWebForwards', { instanceId: selected }) || [];
        if (selected !== picker.value) return;
        table(records, ['域名 / 服务', '来宾端口', '母机端口', '状态', '操作'], rows.map(row => [
          row.domain || row.name, ...ports(row), row.lastError || '已启用', actions([
            button('编辑', () => edit(row)),
            confirmed('移除', () => operation(api, 'deleteWebForward', selected, { id: row.id }, status, () => {
              if (editing?.id === row.id) edit();
              return refresh();
            })),
          ]),
        ]));
      });
    };
    picker.onchange = () => { edit(); void refresh(); };
    const submit = button('添加转发', async () => {
      if (!form.reportValidity()) return;
      const selected = picker.value, current = editing;
      const params = { name: name.value.trim(), guestPort: Number(guestPort.value), hostPort: Number(hostPort.value) };
      if (current) params.id = current.id;
      if (mode.value === 'web') params.domain = params.name;
      if (mode.value !== 'tcp') params.httpsHostPort = Number(https.value);
      await operation(api, current ? 'updateWebForward' : 'createWebForward', selected, params, status, () => {
        if (selected !== picker.value) return;
        if (current === editing) edit();
        return refresh();
      });
    });
    edit();
    form.onsubmit = event => { event.preventDefault(); void submit.onclick(); };
    panel.append(form, actions([submit, cancel, button('刷新规则', refresh)]), status, records);
  });
}
