export function init() {}
export async function get(name) {
  return () => ({ mount: name === './Overview' ? overview : name === './Shell' ? shell : name === './Tasks' ? tasks : mount });
}
function mount(root, api) {
  const style = document.createElement('style');
  style.textContent = `.host-settings{display:grid;gap:14px;max-width:1100px}.host-settings details{border:1px solid var(--edge);border-radius:12px;background:var(--card);padding:16px 18px}.host-settings summary{cursor:pointer;font-weight:650}.host-settings .settings-content{padding-top:16px}.host-settings dl{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:10px;margin:0}.host-settings dl div{padding:12px;border-radius:9px;background:var(--secondary);min-width:0}.host-settings dt{font-size:12px;color:var(--muted)}.host-settings dd{margin:5px 0 0;overflow-wrap:anywhere}.host-settings ul{margin:8px 0;padding-left:20px}.host-settings form{display:grid;grid-template-columns:repeat(auto-fit,minmax(210px,1fr));gap:14px;max-width:800px}.host-settings label{display:grid;gap:7px}.host-settings input{font:inherit;padding:10px;border:1px solid var(--edge);border-radius:8px;background:var(--secondary);color:inherit}.host-settings .save-row{grid-column:1/-1;display:flex;align-items:center;gap:14px}`; 
  const title = document.createElement('h2');
  title.textContent = '宿主机设置';
  const content = document.createElement('div');
  content.className = 'host-settings';
  content.textContent = '正在读取主控配置…';
  root.append(style, title, content);
  api.call('settings').then(value => {
    content.replaceChildren();
    const group = (label, open = false) => {
      const details = document.createElement('details');
      details.open = open;
      const summary = document.createElement('summary');
      summary.textContent = label;
      const body = document.createElement('div');
      body.className = 'settings-content';
      details.append(summary, body);
      content.append(details);
      return body;
    };
    const grid = (parent, rows) => {
      const list = document.createElement('dl');
      for (const [label, detail] of rows) {
        const item = document.createElement('div');
        const term = document.createElement('dt');
        term.textContent = label;
        const description = document.createElement('dd');
        description.textContent = detail == null || detail === '' ? '未配置' : String(detail);
        item.append(term, description);
        list.append(item);
      }
      parent.append(list);
    };

    const host = group('宿主机资源限额', true);
    const form = document.createElement('form');
    const controls = {};
    for (const [key, label] of [['instances', '最大虚拟机数'], ['cpu', '最大分配核心数'], ['memoryBytes', '启动内存配额（GiB）']]) {
      const wrapper = document.createElement('label');
      wrapper.append(document.createTextNode(label));
      const input = document.createElement('input');
      input.type = 'number';
      input.min = '0';
      input.placeholder = '按宿主机容量';
      input.value = value[key] || '';
      if (key === 'memoryBytes') {
        input.step = 'any';
        if (value[key]) input.value = String(Number(value[key]) / 1073741824);
        input.defaultValue = input.value;
      }
      wrapper.append(input);
      form.append(wrapper);
      controls[key] = input;
    }
    const saveRow = document.createElement('div');
    saveRow.className = 'save-row';
    const save = document.createElement('button');
    save.textContent = '保存资源限额';
    const status = document.createElement('span');
    status.setAttribute('role', 'status');
    saveRow.append(save, status);
    form.append(saveRow);
    host.append(form);
    const note = document.createElement('p');
    note.textContent = '配额按所有虚拟机启动内存合计，含关机实例和开通预留。留空时按物理容量限制。';
    host.append(note);
    form.onsubmit = async event => {
      event.preventDefault();
      save.disabled = true;
      try {
        const settings = Object.fromEntries(Object.entries(controls).map(([key, input]) => [key, input.value]));
        if (settings.memoryBytes === controls.memoryBytes.defaultValue)
          settings.memoryBytes = value.memoryBytes || '';
        else if (settings.memoryBytes)
          settings.memoryBytes = String(Math.round(Number(settings.memoryBytes) * 1024) * 1048576);
        await api.call('saveHost', settings);
        status.textContent = '已保存';
      } catch (error) {
        status.textContent = error.message;
      } finally {
        save.disabled = false;
      }
    };

    const networks = group('网络');
    grid(networks, (value.networks || []).map(item => [`${item.name} · ${item.role}`, `${item.switch}${item.natPool ? ` · ${item.natPool}` : ''}`]));
    if (!(value.networks || []).length) grid(networks, [['网络', '尚未配置']]);

    const storage = group('存储池');
    const kinds = { backup: '备份', snapshot: '快照', system: '系统盘', data: '数据盘' };
    grid(storage, (value.storagePools || []).map(pool => [`${pool.name} · ${kinds[pool.kind] || '通用'}`, `${(pool.locations || []).join('、')} · 限额 ${bytes(pool.limitBytes)} · 预留 ${bytes(pool.reserveBytes)}`]));
    grid(storage, (value.drainingPaths || []).map(row => [row.poolName, `${row.path}（不再新加） · ${row.instances} 台`]));
    if (!value.storagePools?.length && !value.drainingPaths?.length) grid(storage, [['存储池', '尚未配置']]);

    const forwarding = group('端口映射与网络灾备');
    grid(forwarding, [
      ['iKuai', `${value.router?.url || '未配置'} · ${value.router?.username || ''} · 密码${value.hasPassword ? '已保存' : '未配置'}`],
      ['母机转发 IP', value.rescueIp], ['显示地址', value.forwardAddress], ['iKuai WAN 接口', value.natInterface],
      ['TCP / UDP 端口池', value.forwardPortStart ? `${value.forwardPortStart}–${value.forwardPortEnd}` : '未配置'],
      ['vsock 端口池', value.vsockPortStart ? `${value.vsockPortStart}–${value.vsockPortEnd}` : '未配置'],
      ['vsock 策略', value.vsockRemoteOnly ? '仅远程访问端口' : '全部允许端口'],
    ]);

    const backup = group('备份与快照');
    grid(backup, [['备份目录', value.backupRoot], ['默认快照一致性', value.snapshotConsistency === 'standard' ? '标准' : '应用一致性']]);

    const media = group('镜像与 VHDX 模板');
    const roots = document.createElement('ul');
    for (const path of value.mediaRoots || []) {
      const row = document.createElement('li');
      row.textContent = path;
      roots.append(row);
    }
    if (!roots.children.length) roots.append(document.createElement('li')).textContent = '尚未配置镜像目录';
    media.append(roots);
  }).catch(error => {
    content.textContent = error.message;
  });
}

async function overview(root, api) {
  const title = document.createElement('h2'); title.textContent = 'Hyper-V 宿主机管理'; root.append(title);
  const style=document.createElement('style');style.textContent=`h2{font-size:23px}section{border:1px solid var(--edge);border-radius:14px;padding:20px;background:var(--card)}h3{font-size:14px;margin:0 0 16px}dl div{display:grid;grid-template-columns:1fr;gap:6px;padding:16px;border:1px solid var(--edge);border-radius:10px;background:var(--secondary)}dd{font-size:20px;font-weight:600}dt{font-size:12px}.resource-bars{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:20px;margin-top:20px}.resource-bars label{display:grid;gap:10px}progress{appearance:none;width:100%;height:9px;border:0;border-radius:10px;overflow:hidden}progress::-webkit-progress-bar{background:var(--edge)}progress::-webkit-progress-value{background:#588cf5;border-radius:10px}`;root.append(style);

  const hostSection = document.createElement('section'); hostSection.style.cssText = 'margin-top:24px';
  const hostTitle = document.createElement('h3'); hostTitle.textContent = '宿主机概览';
  const hostContent = document.createElement('div'); hostContent.textContent = '正在获取…';
  hostSection.append(hostTitle, hostContent); root.append(hostSection);
  api.call('host').then(host => {
    const bytes = value => value == null ? '—' : `${(Number(value) / 1073741824).toFixed(1)} GiB`;
    const values = [
      ['主机名称', host.name], ['操作系统', host.os], ['处理器', `${host.logicalCPU ?? '—'} 核`],
      ['CPU 使用率', host.cpuUse == null ? '—' : `${host.cpuUse}%`],
      ['已分配核心', host.allocatedCPU], ['内存总量', bytes(host.memory)],
      ['物理可用内存', bytes(host.freeMemory)], ['启动内存合计（含关机）', bytes(host.allocatedMemory)],
      ['关机实例启动内存', bytes(host.offMemory)], ['虚拟机当前分配', bytes(host.assignedMemory)],
      ['虚拟机总数', host.instances], ['运行中', host.running], ['默认磁盘目录', host.defaultDiskPath],
    ];
    const list = document.createElement('dl'); list.style.cssText = 'display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:16px';
    for (const [label, value] of values) {
      const item = document.createElement('div'); const term = document.createElement('dt'); term.textContent = label;
      const detail = document.createElement('dd'); detail.style.margin = '4px 0 0'; detail.textContent = value ?? '—';
      item.append(term, detail); list.append(item);
    }
    const bars=document.createElement('div');bars.className='resource-bars';
    for(const [label,value] of [['CPU 使用率',host.cpuUse],['物理内存使用率',host.memory ? (Number(host.memory)-Number(host.freeMemory))/Number(host.memory)*100 : null]]){
      const wrap=document.createElement('label');const text=document.createElement('span');text.textContent=label+' · '+(value==null ? '待上报' : Number(value).toFixed(1)+'%');
      const progress=document.createElement('progress');progress.max=100;progress.value=Math.min(100,Math.max(0,Number(value || 0)));progress.setAttribute('aria-label',label);wrap.append(text,progress);bars.append(wrap);
    }
    hostContent.replaceChildren(list,bars);
  }).catch(error => { hostContent.textContent = error.message; });
  const vmSection = document.createElement('section'); vmSection.style.cssText = 'margin-top:32px;overflow:auto';
  const vmTitle = document.createElement('h3'); vmTitle.textContent = '已接入虚拟机';
  const vmContent = document.createElement('div'); vmContent.textContent = '正在获取…';
  vmSection.append(vmTitle, vmContent); root.append(vmSection);
  api.call('list').then(instances => {
    if (!instances?.length) { vmContent.textContent = '暂无已接入虚拟机'; return; }
    const table = document.createElement('table'); table.style.cssText = 'width:100%;text-align:left;border-collapse:collapse';
    const head = table.createTHead().insertRow();
    for (const label of ['名称','状态','CPU','内存']) { const th = document.createElement('th'); th.textContent = label; th.style.padding = '10px'; head.append(th); }
    const body = table.createTBody();
    const states = {Running:'运行中',Off:'已关机',Paused:'已暂停',Saved:'已保存'};
    for (const vm of instances) {
      const row = body.insertRow();
      for (const value of [vm.name, states[vm.state] ?? vm.state, `${vm.cpu} 核`, `${(vm.memory / 1073741824).toFixed(1)} GiB`]) {
        const cell = row.insertCell(); cell.textContent = value ?? '—'; cell.style.cssText = 'padding:10px;border-top:1px solid var(--edge)';
      }
    }
    vmContent.replaceChildren(table);
  }).catch(error => { vmContent.textContent = error.message; });
}

function shell(root, api) {
  const style = document.createElement('style');
  style.textContent = `.host-shell{display:grid;gap:14px}.host-shell textarea{min-height:92px;font:13px/1.55 ui-monospace,Consolas,monospace}.host-shell pre{min-height:300px;max-height:60vh;overflow:auto;margin:0;padding:16px;border-radius:10px;background:var(--secondary);white-space:pre-wrap;overflow-wrap:anywhere}.host-shell .shell-note{color:var(--muted);font-size:12px}.host-shell .shell-actions{display:flex;gap:8px;align-items:center}`;
  const panel = document.createElement('section');
  panel.className = 'host-shell';
  const title = document.createElement('h2');
  title.textContent = '宿主机交互 Shell';
  const command = document.createElement('textarea');
  command.setAttribute('aria-label', 'PowerShell 命令');
  command.placeholder = '输入 PowerShell 命令，Ctrl + Enter 执行';
  const note = document.createElement('p');
  note.className = 'shell-note';
  note.textContent = '命令在同一个 PowerShell 会话中持续运行，会话空闲 30 分钟后关闭。';
  const actions = document.createElement('div');
  actions.className = 'shell-actions';
  const run = document.createElement('button');
  run.type = 'button';
  run.textContent = '执行';
  const close = document.createElement('button');
  close.type = 'button';
  close.textContent = '关闭会话';
  const status = document.createElement('span');
  status.setAttribute('role', 'status');
  actions.append(run, close, status);
  const output = document.createElement('pre');
  output.textContent = '正在启动 PowerShell…';
  panel.append(title, output, command, note, actions);
  root.append(style, panel);
  let sessionId = '';
  let polling = false;
  let closed = false;
  let timer;
  async function stop() {
    if (closed) return;
    closed = true;
    clearInterval(timer);
    if (sessionId) await api.call('hostShellClose', { sessionId }).catch(() => {});
  }
  async function poll() {
    if (!sessionId || polling || closed) return;
    polling = true;
    try {
      const result = await api.call('hostShellRead', { sessionId });
      if (result.output) {
        output.textContent = (output.textContent + result.output).slice(-180000);
        output.scrollTop = output.scrollHeight;
      }
      if (result.closed) {
        status.textContent = 'Shell 进程已退出';
        closed = true;
        clearInterval(timer);
      }
    } catch (error) {
      status.textContent = error.message;
      closed = true;
      clearInterval(timer);
    } finally {
      polling = false;
    }
  }
  run.onclick = async () => {
    if (!command.value.trim() || !sessionId || closed) return;
    run.disabled = true;
    try {
      await api.call('hostShellWrite', { sessionId, input: command.value });
      command.value = '';
      command.focus();
    } catch (error) {
      status.textContent = error.message;
    } finally {
      run.disabled = false;
    }
  };
  command.addEventListener('keydown', event => {
    if (event.key === 'Enter' && event.ctrlKey) {
      event.preventDefault();
      run.click();
    }
  });
  close.onclick = stop;
  api.call('hostShellStart').then(result => {
    sessionId = result.sessionId;
    output.textContent = '';
    status.textContent = '已连接';
    timer = setInterval(poll, 400);
  }).catch(error => {
    output.textContent = error.message;
    status.textContent = '连接失败';
    closed = true;
  });
  const observer = new MutationObserver(() => {
    if (!root.isConnected) {
      observer.disconnect();
      stop();
    }
  });
  observer.observe(document.documentElement, { childList: true, subtree: true });
}

async function tasks(root, api) {
  const style = document.createElement('style');
  style.textContent = `.task-toolbar{display:flex;align-items:center;gap:12px;flex-wrap:wrap}.task-toolbar input{max-width:320px}.task-summary{display:flex;gap:18px;flex-wrap:wrap;color:var(--muted);font-size:13px}.task-table{width:100%;border-collapse:collapse}.task-table th,.task-table td{padding:11px 12px;border-bottom:1px solid var(--edge);text-align:left;white-space:nowrap}.task-table th{position:sticky;top:0;background:var(--secondary);font-size:12px}.task-name{font-weight:600}.task-memory{display:grid;grid-template-columns:minmax(80px,1fr) 120px;align-items:center;gap:10px}.task-memory progress{width:100%;height:7px}.task-end{color:var(--warn)}`;
  const panel = document.createElement('section');
  const toolbar = document.createElement('div');
  toolbar.className = 'task-toolbar';
  const heading = document.createElement('h2');
  heading.textContent = '宿主机任务管理器';
  const search = document.createElement('input');
  search.type = 'search';
  search.placeholder = '筛选进程';
  search.setAttribute('aria-label', '筛选进程');
  const refresh = document.createElement('button');
  refresh.type = 'button';
  refresh.textContent = '刷新';
  const status = document.createElement('p');
  status.setAttribute('role', 'status');
  const summary = document.createElement('div');
  summary.className = 'task-summary';
  const listing = document.createElement('div');
  listing.style.cssText = 'overflow:auto;max-height:70vh';
  toolbar.append(heading, search, refresh);
  panel.append(toolbar, summary, status, listing);
  root.append(style, panel);
  let processes = [];
  let host = {};
  function draw() {
    const query = search.value.trim().toLocaleLowerCase();
    const rows = processes.filter(process => process.name.toLocaleLowerCase().includes(query));
    const table = document.createElement('table');
    table.className = 'task-table';
    const head = table.createTHead().insertRow();
    for (const label of ['进程', 'PID', 'CPU 时间', '内存', '线程', '句柄', '操作']) {
      const cell = document.createElement('th');
      cell.textContent = label;
      head.append(cell);
    }
    const body = table.createTBody();
    for (const process of rows) {
      const row = body.insertRow();
      const name = row.insertCell();
      name.className = 'task-name';
      name.textContent = process.name;
      row.insertCell().textContent = String(process.processId);
      row.insertCell().textContent = `${Number(process.cpuSeconds || 0).toFixed(1)} 秒`;
      const memory = row.insertCell();
      memory.className = 'task-memory';
      const bar = document.createElement('progress');
      bar.max = 100;
      bar.value = host.memory ? Math.min(100, Number(process.memoryBytes || 0) / Number(host.memory) * 100) : 0;
      bar.setAttribute('aria-label', '物理内存占比');
      const memoryText = document.createElement('span');
      memoryText.textContent = bytes(process.memoryBytes);
      memory.append(bar, memoryText);
      row.insertCell().textContent = String(process.threads ?? '—');
      row.insertCell().textContent = String(process.handles ?? '—');
      const action = row.insertCell();
      const end = document.createElement('button');
      end.type = 'button';
      end.className = 'task-end';
      end.textContent = '结束任务';
      end.onclick = async () => {
        if (!window.confirm(`结束进程 ${process.name}（PID ${process.processId}）？`)) return;
        end.disabled = true;
        try {
          await api.call('stopHostProcess', { processId: process.processId, startTime: process.startTime });
          status.textContent = `${process.name} 已结束`;
          await load();
        } catch (error) {
          status.textContent = error.message;
          end.disabled = false;
        }
      };
      action.append(end);
    }
    listing.replaceChildren(table);
    if (!rows.length) listing.textContent = '没有匹配的进程';
  }
  async function load() {
    refresh.disabled = true;
    status.textContent = '正在读取进程…';
    try {
      [processes, host] = await Promise.all([api.call('hostProcesses'), api.call('host', { refresh: true })]);
      summary.replaceChildren();
      for (const value of [`${processes.length} 个进程`, `CPU ${host.logicalCPU ?? '—'} 核`, `内存 ${bytes(host.memory)}`]) {
        const item = document.createElement('span');
        item.textContent = value;
        summary.append(item);
      }
      status.textContent = `更新于 ${new Date().toLocaleTimeString()}`;
      draw();
    } catch (error) {
      status.textContent = error.message;
      listing.replaceChildren();
    } finally {
      refresh.disabled = false;
    }
  }
  search.oninput = draw;
  refresh.onclick = load;
  await load();
}

function bytes(value) {
  if (value == null) return '—';
  const size = Number(value);
  const unit = size >= 1099511627776 ? ['TiB', 1099511627776] : ['GiB', 1073741824];
  return `${(size / unit[1]).toFixed(1)} ${unit[0]}`;
}
