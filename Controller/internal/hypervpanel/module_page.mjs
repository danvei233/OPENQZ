export function init() {}
export async function get() { return () => ({ mount }); }

const moduleFunctions = __MODULE_FUNCTIONS__;
const moduleSummary = __MODULE_SUMMARY__;
const moduleName = __MODULE_NAME__;

const labels = {
  listInstances: '读取虚拟机列表', getInstance: '读取虚拟机详情', updateInstance: '修改配置',
  powerInstance: '电源操作', reinstallInstance: '重装系统', setGuestPassword: '修改客户机密码',
  getCapacity: '读取宿主机容量', createInstance: '开通虚拟机', deleteInstance: '删除虚拟机',
  getHost: '读取宿主机信息', getHostNetwork: '读取宿主机网络', ping: 'Ping 检测',
  tcpPing: 'TCP 连接检测', discoverStorage: '扫描存储位置',
  enableGuestForward: '切换到 GuestService 转发', restoreIkuaiForward: '恢复 iKuai 转发',
  getNetwork: '读取网络配置', applyNetwork: '应用客户机网络', setNetworkEnabled: '启用或断开网卡',
  listStoragePools: '读取存储池', listVolumes: '读取磁盘', applyVolumes: '修改磁盘配置',
  listSnapshots: '读取快照', createSnapshot: '创建快照',
  restoreSnapshot: '还原快照', deleteSnapshot: '删除快照', listBackups: '读取备份',
  createBackup: '创建备份', verifyBackup: '校验备份', restoreBackup: '还原备份',
  deleteBackup: '删除备份', listMappings: '读取端口映射', applyMapping: '新增或修改映射',
  deleteMapping: '删除端口映射', listMedia: '读取镜像', refreshMedia: '刷新镜像目录',
  setMountedMedia: '挂载或卸载镜像', setBootOrder: '修改启动顺序',
};

const schemas = {
  updateInstance: [['name', '虚拟机名称'], ['cpu', 'CPU 核心数', 'number'], ['memoryBytes', '内存（字节）', 'number']],
  powerInstance: [['action', '电源操作', 'select', ['start', 'shutdown', 'reboot', 'force_off', 'force_reset', 'pause', 'resume']]],
  setGuestPassword: [['username', '客户机用户名'], ['password', '新密码', 'password']],
  applyNetwork: [['attachmentId', '网卡 ID', 'number'], ['cidr', 'IPv4/CIDR'], ['gateway', '网关'], ['dns', 'DNS（逗号分隔）']],
  setNetworkEnabled: [['attachmentId', '网卡 ID', 'number'], ['enabled', '网卡状态', 'select', ['true', 'false']], ['egressBitsSec', '出口限速（bit/s）', 'number']],
  applyVolumes: [['volumeId', '磁盘 ID', 'number'], ['sizeBytes', '容量（字节）', 'number'], ['maximumIops', '最大 IOPS', 'number']],
  createSnapshot: [['id', '快照 ID', 'number'], ['name', '快照名称'], ['consistency', '一致性', 'select', ['application', 'standard']]],
  restoreSnapshot: [['id', '快照 ID', 'number']],
  deleteSnapshot: [['id', '快照 ID', 'number']],
  createBackup: [['id', '备份 ID', 'number']],
  verifyBackup: [['id', '备份 ID', 'number']],
  restoreBackup: [['id', '备份 ID', 'number']],
  deleteBackup: [['id', '备份 ID', 'number']],
  applyMapping: [['id', '映射 ID', 'number'], ['attachmentId', '网卡 ID', 'number'], ['interface', 'iKuai WAN 接口'], ['ip', '目标 NAT IP'], ['protocol', '协议', 'select', ['tcp', 'udp', 'tcp+udp']], ['externalPort', '公网端口', 'number'], ['internalPort', '客户机端口', 'number']],
  deleteMapping: [['id', '映射 ID', 'number']],
  enableGuestForward: [['id', '映射 ID', 'number'], ['hostPort', '宿主机转发端口', 'number']],
  restoreIkuaiForward: [['id', '映射 ID', 'number']],
  ping: [['target', '目标 IP 或主机名'], ['timeoutMs', '超时（毫秒）', 'number']],
  tcpPing: [['target', '目标 IP 或主机名'], ['port', '目标端口', 'number'], ['timeoutMs', '超时（毫秒）', 'number']],
  setMountedMedia: [['mediaId', '镜像 ID', 'number']],
  setBootOrder: [['devices', '启动设备（逗号分隔）']],
};

async function mount(root, api) {
  const title = document.createElement('h2');
  title.textContent = moduleName;
  const description = document.createElement('p');
  description.textContent = moduleSummary;
  const actions = document.createElement('div');
  actions.style.cssText = 'display:flex;gap:8px;flex-wrap:wrap;margin:18px 0';
  const refresh = document.createElement('button');
  refresh.type = 'button';
  refresh.textContent = '刷新数据';
  const output = document.createElement('div');
  output.style.cssText = 'overflow:auto;padding:12px;border:1px solid var(--edge);border-radius:8px;min-height:80px';
  const operation = document.createElement('select');
  operation.style.cssText = fieldStyle;
  for (const name of moduleFunctions) {
    const option = document.createElement('option');
    option.value = name;
    option.textContent = labels[name] || name;
    operation.append(option);
  }
  const instance = field('云主机 ID', 'number');
  const task = field('任务 ID', 'number');
  const params = document.createElement('div');
  params.style.cssText = 'display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:12px;margin:12px 0';
  const run = document.createElement('button');
  run.type = 'button';
  run.textContent = '执行';
  actions.append(refresh, operation);
  root.append(title, description, actions, instance.wrapper, task.wrapper, params, run, output);

  function renderFields() {
    params.replaceChildren();
    for (const [key, label, type = 'text', choices] of schemas[operation.value] || []) {
      const control = field(label, type, choices);
      control.input.dataset.key = key;
      params.append(control.wrapper);
    }
  }
  operation.addEventListener('change', renderFields);
  renderFields();

  function renderResult(target, result) {
    target.replaceChildren();
    if (Array.isArray(result) && result.length && result.every((row) => row && typeof row === 'object')) {
      const table = document.createElement('table');
      table.style.cssText = 'width:100%;border-collapse:collapse;text-align:left';
      const columns = [...new Set(result.flatMap((row) => Object.keys(row)))];
      const head = document.createElement('tr');
      for (const key of columns) {
        const cell = document.createElement('th');
        cell.textContent = key;
        cell.style.cssText = 'padding:8px;border-bottom:1px solid var(--edge)';
        head.append(cell);
      }
      table.append(head);
      for (const row of result) {
        const tr = document.createElement('tr');
        for (const key of columns) {
          const cell = document.createElement('td');
          const value = row[key];
          cell.textContent = value && typeof value === 'object' ? JSON.stringify(value) : String(value ?? '—');
          cell.style.cssText = 'padding:8px;border-bottom:1px solid var(--edge);overflow-wrap:anywhere';
          tr.append(cell);
        }
        table.append(tr);
      }
      target.append(table);
      return;
    }
    const pre = document.createElement('pre');
    pre.style.cssText = 'white-space:pre-wrap;overflow-wrap:anywhere;margin:0';
    pre.textContent = JSON.stringify(result, null, 2);
    target.append(pre);
  }
  async function call(name, body = {}) {
    output.textContent = '正在读取…';
    try {
      const result = await api.call(name, body);
      renderResult(output, result);
      return result;
    } catch (error) {
      output.textContent = error.message || String(error);
      throw error;
    }
  }
  refresh.onclick = () => {
    const readActions = {
      '网络管理': ['getHost', 'getHostNetwork'],
      '存储管理': ['listStoragePools'],
      '快照管理': ['listSnapshots'],
      '备份管理': ['listBackups'],
      '端口映射': ['listMappings'],
      '镜像与启动介质': ['listMedia'],
      '基础生命周期': ['listInstances', 'getCapacity'],
    }[moduleName] || moduleFunctions.filter((name) => name.startsWith('list') || name === 'getCapacity' || name === 'getNetwork' || name === 'getInstance');
    if (!readActions.length) {
      output.textContent = '该页面的读取接口尚未接入。';
      return;
    }
    output.textContent = '正在读取…';
    Promise.all(readActions.filter((name) => moduleFunctions.includes(name)).map(async (name) => ({
      section: labels[name] || name,
      value: await api.call(name, { instanceId: Number(instance.input.value) || 0 }),
    }))).then((sections) => {
      output.replaceChildren();
      for (const section of sections) {
        const heading = document.createElement('h3');
        heading.textContent = section.section;
        output.append(heading);
        const result = document.createElement('div');
        output.append(result);
        renderResult(result, section.value);
      }
    }).catch((error) => { output.textContent = error.message || String(error); });
  };
  run.onclick = async () => {
    const name = operation.value;
    const values = {};
    for (const input of params.querySelectorAll('[data-key]')) {
      if (!input.value.trim()) continue;
      const key = input.dataset.key;
      if (input.type === 'number') values[key] = Number(input.value);
      else if (key === 'enabled') values[key] = input.value === 'true';
      else if (key === 'dns' || key === 'devices') values[key] = input.value.split(',').map((item) => item.trim()).filter(Boolean);
      else values[key] = input.value;
    }
    try {
      await call(name, {
        instanceId: Number(instance.input.value) || 0,
        taskId: Number(task.input.value) || 0,
        params: values,
      });
    } catch {}
  };
  refresh.click();
}

const fieldStyle = 'font:inherit;color:inherit;background:var(--secondary);border:1px solid var(--edge);border-radius:8px;padding:8px';
function field(label, type = 'text', choices) {
  const wrapper = document.createElement('label');
  wrapper.textContent = label;
  wrapper.style.cssText = 'display:grid;gap:6px;margin:8px 0';
  const input = choices ? document.createElement('select') : document.createElement('input');
  if (choices) {
    for (const choice of choices) {
      const option = document.createElement('option');
      option.value = choice;
      option.textContent = choice;
      input.append(option);
    }
  } else {
    input.type = type;
  }
  input.style.cssText = fieldStyle;
  wrapper.append(input);
  return { wrapper, input };
}
