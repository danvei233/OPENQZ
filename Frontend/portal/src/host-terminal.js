import {Terminal} from '@xterm/xterm';
import {FitAddon} from '@xterm/addon-fit';
import css from '@xterm/xterm/css/xterm.css';

export function init() {}
export async function get(name) {
  return () => ({mount: (root, api) => mount(root, api, name)});
}
function mount(root, api, name) {
  const guest = name === './GuestShell';
  const style = document.createElement('style');
  style.textContent = css + `
    .host-pty{height:clamp(320px,68vh,900px);background:#101419;padding:8px;border-radius:8px}
    .host-pty-bar{display:flex;flex-wrap:wrap;gap:1em;align-items:center;margin:8px 0 16px}
    .host-pty-bar select{background:var(--secondary);border:1px solid var(--edge);border-radius:7px;color:inherit;padding:8px;max-width:100%}
    .host-pty-bar span{font-size:13px;color:var(--muted);margin-left:auto}`;
  const bar = document.createElement('div');
  bar.className = 'host-pty-bar';
  const title = document.createElement('strong');
  title.textContent = guest ? 'Guest 终端' : name === './Bash' ? '宿主机 Bash' : '宿主机 PowerShell';
  bar.append(title);
  const select = document.createElement('select');
  select.setAttribute('aria-label','选择虚拟机');
  if (guest) bar.append(select);
  const status = document.createElement('span');
  status.setAttribute('role','status');
  const button = document.createElement('button');
  bar.append(status,button);
  const pane = document.createElement('div');
  pane.className = 'host-pty';
  root.replaceChildren(style,bar,pane);
  const term = new Terminal({cursorBlink:true,scrollback:4000,fontSize:15,theme:{background:'#101419'}});
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.open(pane);
  let session, generation=0, dead=false, timer, chain=Promise.resolve();
  async function open() {
    if (!guest) return api.call('hostShellStart');
    const instanceId=select.value;
    const {handle}=await api.call('guestShell',{instanceId,op:'open'});
    return {instanceId,handle};
  }
  function send(target, op, params={}) {
    if (!guest) return api.call('hostShell'+op,{...target,...params});
    if (op==='Write') params={data:btoa(String.fromCharCode(...new TextEncoder().encode(params.input)))};
    return api.call('guestShell',{...target,op:op.toLowerCase(),...params});
  }
  function close() {
    generation++;
    clearTimeout(timer);
    if (session) send(session,'Close').catch(()=>{});
    session=null;
    select.disabled=false;
    button.textContent='连接';
    status.textContent='已断开';
  }
  function fail(e) { close(); status.textContent=e.message || '连接失败'; }
  async function start() {
    close();
    const key=generation;
    status.textContent='连接中';
    select.disabled=button.disabled=true;
    try {
      const target=await open();
      if (dead || key!==generation) {await send(target,'Close');return;}
      term.reset();
      fit.fit();
      session=target;
      await send(target,'Resize',{cols:term.cols,rows:term.rows});
      if (key!==generation) return;
      status.textContent='已连接';
      button.textContent='断开';
      term.focus();
      async function read() {
        try {
          const r=await send(target,'Read');
          if (key!==generation) return;
          const bytes=Uint8Array.from(atob(r.output||r.data||''),c=>c.charCodeAt(0));
          if (bytes.length) await new Promise(done=>term.write(bytes,done));
          if (key!==generation) return;
          if (r.closed||r.eof) {close();return;}
          timer=setTimeout(read,bytes.length?0:80);
        } catch(e) { if (key===generation) fail(e); }
      }
      read();
    } catch(e) { if (key===generation) fail(e); }
    finally { button.disabled=false; }
  }
  term.onData(data=>{
    const target=session;
    if (!target) return;
    for (const input of data.match(/[\s\S]{1,1024}/gu)||[]) {
      chain=chain.then(()=>target===session?send(target,'Write',{input}):null)
        .catch(e=>{if (target===session) fail(e);});
    }
  });
  term.onResize(({cols,rows})=>{if (session) send(session,'Resize',{cols,rows}).catch(()=>{});});
  const resize=new ResizeObserver(()=>{if (pane.clientWidth) fit.fit();});
  resize.observe(pane);
  button.onclick=()=>session?close():start();
  if (guest) {
    close();
    button.disabled=true;
    status.textContent='正在读取虚拟机';
    api.call('list').then(rows=>{
      if (dead) return;
      for (const m of rows) select.add(new Option(`${m.name} · #${m.id}`,m.id));
      button.disabled=!rows.length;
      status.textContent=rows.length?'请选择虚拟机':'暂无已接管的虚拟机';
    }).catch(fail);
  } else start();
  function dispose() {
    if (dead) return;
    dead=true;
    close();
    resize.disconnect();
    obs.disconnect();
    term.dispose();
  }
  const obs=new MutationObserver(()=>{if (!root.isConnected) dispose();});
  obs.observe(document.documentElement,{childList:true,subtree:true});
  return dispose;
}
