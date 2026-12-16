export function init() {}
export async function get() { return () => ({ mount }); }

function mount(root, api) {
  const title = document.createElement('h2');
  title.textContent = 'GuestService';
  const refresh = document.createElement('button');
  refresh.type = 'button';
  refresh.textContent = '刷新连接';
  const style=document.createElement('style');style.textContent=`h2{font-size:23px}.guest-summary{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:14px}.guest-summary div{padding:20px;border:1px solid var(--edge);border-radius:12px;background:var(--card);display:grid;gap:10px}.guest-summary strong{font-size:28px;font-variant-numeric:tabular-nums}.guest-summary span{font-size:12px;color:var(--muted)}.guest-table{overflow:auto;border:1px solid var(--edge);border-radius:12px;background:var(--card);padding:12px}td{font-size:13px}th{font-size:12px;background:var(--secondary)}`;
  const summary=document.createElement('div');summary.className='guest-summary';
  const status = document.createElement('p');
  const table = document.createElement('table');
  table.style.cssText = 'width:100%;border-collapse:collapse';
  const render = async () => {
    status.textContent = '正在读取来宾连接…';
    try {
      const guests = await api.call('connections');
      summary.replaceChildren();
      for (const [label,value] of [['已接入',(guests || []).length],['在线',(guests || []).filter(row=>row.state==='online').length],['离线',(guests || []).filter(row=>row.state!=='online').length]]){
        const item=document.createElement('div');const text=document.createElement('span');text.textContent=label;const count=document.createElement('strong');count.textContent=value;item.append(text,count);summary.append(item);
      }
      const head = document.createElement('tr');
      for (const label of ['实例', '宿主引用', '状态', '系统 / 主机名', 'Agent', '通信方式', '最近在线']) {
        const cell = document.createElement('th');
        cell.textContent = label;
        cell.style.cssText = 'text-align:left;padding:8px;border-bottom:1px solid var(--edge)';
        head.append(cell);
      }
      const body = (guests || []).map(guest => {
        const row = document.createElement('tr');
        for (const value of [guest.instance?.id, guest.instance?.providerRef, guest.state === 'online' ? '在线' : guest.state, [guest.environment?.distribution || guest.environment?.os, guest.environment?.hostname].filter(Boolean).join(' · '), guest.environment?.agentVersion, guest.environment?.transport, guest.lastSeenAt ? new Date(guest.lastSeenAt).toLocaleString() : '—']) {
          const cell = document.createElement('td');
          cell.textContent = value ?? '—';
          cell.style.cssText = 'padding:8px;border-bottom:1px solid var(--edge)';
          row.append(cell);
        }
        return row;
      });
      table.replaceChildren(head, ...body);
      status.textContent = `${body.length} 个 Guest 连接`;
    } catch (error) {
      status.textContent = error.message || String(error);
    }
  };
  refresh.onclick = render;
  const wrapper=document.createElement('div');wrapper.className='guest-table';wrapper.append(table);
  root.append(style,title, refresh,summary, status, wrapper);
  void render();
}
