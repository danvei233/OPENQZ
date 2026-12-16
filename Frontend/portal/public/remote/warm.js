// Warm only the engine used by this browser, after the machine view is idle.
// No grant, node query or guest connection is created here.
(() => {
  const net = navigator.connection
  if (net?.saveData || /(^|-)2g$/.test(net?.effectiveType)) return
  let started = false
  const observer = new MutationObserver(check)
  function check() {
    if (started || document.hidden || !document.querySelector('.dashboard-page__remote-card,.remote-page,.dashboard-page__remote-connect-btn')) return
    const panel = document.querySelector('.dashboard-page__remote-card,.remote-page')
    if (!panel || !/Hyper-V 控制台|网页远程桌面|网页 RDP|Web RDP|Windows 网页/.test(panel.innerText)) return
    started = true
    observer.disconnect()
    document.removeEventListener('visibilitychange', check)
    const load = () => {
      const dir = typeof WebAssembly === 'object' && 'Suspending' in WebAssembly ? 'jspi/' : ''
      fetch('/remote/rdp/'+dir+'sdl-freerdp.wasm', {priority:'low', credentials:'same-origin'})
        .then(r => r.ok && r.arrayBuffer()).catch(()=>{})
    }
    if (window.requestIdleCallback) requestIdleCallback(load,{timeout:1800})
    else setTimeout(load,450)
  }
  observer.observe(document.getElementById('app'),{childList:true,subtree:true})
  document.addEventListener('visibilitychange',check)
  check()
})()
