// The three upstream engines speak their own protocols. This adapter only
// selects the transport and strips its one JSON handshake before binary I/O.
(() => {
  'use strict'
  const NativeSocket = window.WebSocket
  const launch = location.hash.slice(1)
  const relay = launch.startsWith('relay:')
  const compatGraphics = launch.startsWith('compat:')
  const resume = compatGraphics || relay || launch.startsWith('resume:')
  const traffic = { rx: 0, tx: 0, lastRx: 0 }
  let continuation = '', used = false, exiting = false, hiddenAt = 0, retryTimer, liveSince = 0
  let pendingRetry
  function reopen(path) {
    if (exiting || !continuation || document.hidden || !navigator.onLine) return
    exiting = true
    clearTimeout(retryTimer)
    closeTransport()
    // Reload the protocol engine, including its WASM workers, in the same tab.
    history.replaceState(null, '', location.pathname + (path === 'relay' ? '#relay:' : path === 'compat' ? '#compat:' : '#resume:') + continuation)
    location.reload()
  }
  function retry(message = '连接中断，正在恢复…', path) {
    if (exiting || document.hidden || !navigator.onLine) return
    if (!continuation) return status('连接已断开，请从实例页重新打开', true)
    clearTimeout(retryTimer)
    pendingRetry = { message, path }
    update('connecting',message)
    retryTimer = setTimeout(() => reopen(path), 900)
  }
  history.replaceState(null, '', location.pathname)
  window.opener = null
  const el = id => document.getElementById(id)
  const mode = location.pathname.split('/')[2]
  let active, rfb, connected = false, prepared, pendingTransport
  const terminals = new Set()
  let nextGrant = Promise.resolve()
  // Each SSH tab has its own socket. Serialize only the exchange of rotating grants.
  function terminalGrant() {
    const grant = nextGrant.then(async () => {
      if (used) await authorize(continuation, true)
      used = true
      return oqz.info
    })
    nextGrant = grant.catch(() => {})
    return grant
  }
  function closeTransport() {
    for (const socket of terminals) socket.close()
    active?.close()
    if (active !== pendingTransport) pendingTransport?.close()
  }
  let state = {phase:'connecting', message:'正在核对实例…'}
  function update(phase, message = '') {
    state = {phase, message}
    window.dispatchEvent(new CustomEvent('oq-state',{detail:state}))
  }
  function status(message, error = false) {
    if (error) update('error', message)
    else if (state.phase === 'connecting') update('connecting', message)
  }
  class RemoteSocket extends EventTarget {
    static CONNECTING = 0
    static OPEN = 1
    static CLOSING = 2
    static CLOSED = 3
    CONNECTING = 0
    OPEN = 1
    CLOSING = 2
    CLOSED = 3
    readyState = 0
    binaryType = 'arraybuffer'
    protocol = 'binary'
    extensions = ''
    constructor(url, preconnect = false) {
      super()
      this.url = url
      if (mode === 'ssh') {
        terminals.add(this)
        oqz.ready.then(terminalGrant).then(grant=>{this.grant=grant; this.connect(grant.direct)}).catch(e=>this.fail(e.message))
        return
      }
      if (active && active.readyState !== 3) throw new Error('已有连接正在运行')
      active = this
      oqz.ready.then(async () => {
        if (prepared && preconnect !== true) {
          const transport = await prepared
          if (transport.readyState !== 1) throw Error('连接已结束，请从原实例重新打开')
          this.ws = transport.ws
          pendingTransport = null
          transport.onmessage = e => this.emit(new MessageEvent('message', {data:e.data}))
          transport.onclose = e => { this.readyState = 3; this.emit(new CloseEvent('close', {code:e.code})) }
          this.readyState = 1
          this.emit(new Event('open'))
        } else this.connect(relay ? '' : oqz.info.direct)
      }).catch(e => this.fail(e.message))
    }
    emit(e) {
      this.dispatchEvent(e)
      this[`on${e.type}`]?.(e)
    }
    get bufferedAmount() { return this.ws?.bufferedAmount || 0 }
    close() {
      if (this.readyState >= 2) return
      terminals.delete(this)
      this.readyState = 2
      this.ws?.close()
    }
    send(data) {
      if (this.readyState !== 1) throw new Error('连接尚未就绪')
      this.ws.send(data)
      traffic.tx += data.byteLength ?? data.size ?? data.length ?? 0
    }
    fail(msg) {
      if (this.readyState === 3) return
      this.readyState = 3
      this.ws?.close()
      terminals.delete(this)
      if (mode !== 'ssh' || !terminals.size) status(msg, true)
      this.emit(new Event('error'))
      this.emit(new CloseEvent('close', { code: 1006 }))
    }
    connect(direct) {
      if (this.readyState !== 0) return
      status(direct ? '正在直连节点…' : '正在通过主控连接…')
      let ws
      try {
        ws = new NativeSocket(direct || `wss://${location.host}/api/v1/remote/socket`, ['binary', 'oqz.' + (this.grant || oqz.info).ticket])
      } catch {
        return direct ? this.connect('') : this.fail('无法连接主控')
      }
      this.ws = ws
      ws.binaryType = 'arraybuffer'
      let timer = setTimeout(() => ws.close(), direct ? 2800 : 12000)
      ws.onopen = () => {
        clearTimeout(timer)
        timer = setTimeout(() => ws.close(), 49000)
        if (direct) ws.send('connect')
        status('正在等待虚拟机…')
      }
      ws.onmessage = e => {
        if (this.readyState === 0) {
          clearTimeout(timer)
          let meta
          try { meta = JSON.parse(e.data) } catch { return this.fail('节点返回了无效的握手消息') }
          if (!meta.ready) return this.fail(meta.error || '节点拒绝了连接')
          if (oqz.info.protocol === 'vmconnect') oqz.consolePin = meta.password
          if (rfb && meta.password) rfb.addEventListener('credentialsrequired', () => rfb.sendCredentials({password: meta.password}), {once:true})
          this.readyState = 1
          connected = true
          liveSince = Date.now()
          Object.assign(traffic, { rx: 0, tx: 0, lastRx: 0 })
          oqz.route = direct ? '节点直连' : '主控中转'
          status(direct ? '节点直连' : '主控中转')
          if (mode === 'rdp') status('正在加载远程画面…')
          this.emit(new Event('open'))
          return
        }
        if (this.readyState === 1) {
          traffic.rx += e.data.byteLength ?? e.data.length ?? 0
          traffic.lastRx = performance.now()
          this.emit(new MessageEvent('message', {data: e.data}))
        }
      }
      ws.onclose = e => {
        clearTimeout(timer)
        if (this.readyState === 3) return
        if (this.readyState === 0 && direct) return this.connect('')
        if (this.readyState === 0) return this.fail('连接失败，请从原实例重新打开')
        terminals.delete(this)
        connected = [...terminals].some(t => t.readyState === 1)
        this.readyState = 3
        if (!terminals.size && !exiting && state.phase !== 'login' && state.phase !== 'error') {
          if (Date.now() - liveSince > 7000 && !e.wasClean) retry()
          else if (mode !== 'ssh' || !e.wasClean) status('连接已结束', true)
        }
        this.emit(new CloseEvent('close', {code:e.code, wasClean:e.wasClean}))
      }
    }
  }
  for (const name of ['onopen','onclose','onmessage','onerror']) {
    Object.defineProperty(RemoteSocket.prototype, name, {
      get() { return this['_' + name] }, set(fn) { this['_' + name] = fn }
    })
  }
  window.WebSocket = RemoteSocket
  const oqz = window.oqz = {
    reopen, resume, traffic, compatGraphics,
    recover(reason) {
      if (exiting || document.hidden || state.phase !== 'desktop' || !navigator.onLine) return
      const detail = {graphics:'多次操作后画面仍未更新', decoder:'视频解码停滞，改用兼容图形', reader:'远程画面读取停滞', writer:'发送队列阻塞', silent:'多次操作未收到响应'}[reason]
      // Only timestamps survive the reload. Never persist the grant or replay input.
      try {
        const key = 'oqz.recovery'
        const attempts = JSON.parse(sessionStorage.getItem(key) || '[]').filter(t => Date.now() - t < 90000)
        if (attempts.length >= 2) return this.failed(`${detail}，请检查网络后重新连接`)
        sessionStorage.setItem(key, JSON.stringify([...attempts, Date.now()]))
      } catch { /* storage may be disabled */ }
      retry(`${detail}，正在恢复…`, reason === 'decoder' ? 'compat' : ['silent', 'writer'].includes(reason) && this.route === '节点直连' ? 'relay' : undefined)
    },
    get state() { return state },
    get canRetry() { return !!continuation },
    get rfb() { return rfb },
    get online() { return connected },
    show() { if (state.phase !== 'desktop') update('desktop') },
    submit(user,password) {
      el('user').value = user
      update('connecting','正在登录远程桌面…')
      this.start(password)
    },
    exit() {
      exiting = true
      continuation = ''
      clearTimeout(retryTimer)
      closeTransport()
      window.close()
      update('closed','连接已断开')
    },
    failed(msg) {
      prepared = null
      closeTransport()
      pendingTransport = null
      document.body.classList.remove('oq-auto')
      status(msg, true)

    },
    loginFailed() {
      pendingRetry = null
      clearTimeout(retryTimer)
      liveSince = 0
      document.body.classList.remove('session','oq-auto')
      el('pass').value = ''
      el('endBar').hidden = true
      update('login','系统登录失败，请核对用户名和密码')
    },
    // GuestService can be in a 30s reconnect backoff. Establish the private
    // route before starting FreeRDP's shorter protocol negotiation timer.
    async prepareRDP() {
      await this.ready
      pendingRetry = null
      clearTimeout(retryTimer)
      update('connecting','正在连接远程桌面…')
      if (used) {
        if (!continuation) throw Error('请从实例页重新授权')
        liveSince = 0
        closeTransport()
        await authorize(continuation,true)
        prepared = active = null
      }
      used = true
      const transport = new RemoteSocket('', true)
      pendingTransport = transport
      prepared = new Promise((resolve,reject) => {
        transport.onopen = () => resolve(transport)
        transport.onclose = () => reject(Error(state.message || '连接未就绪，请重试'))
      })
      await prepared
      active = null
    },
    ready: new Promise((resolve,reject) => document.addEventListener('DOMContentLoaded', async () => {
      try {
        const info = await authorize(resume ? launch.slice(launch.indexOf(':') + 1) : launch, resume)
        document.title = `${info.name} · ${{ssh:'SSH',rdp:'RDP',vnc:'PVE · VNC',vmconnect:'Hyper-V · VMConnect'}[info.protocol]}`
        status('正在准备客户端…')
        const login = info.login
        delete info.login
        window.dispatchEvent(new Event('oq-device'))
        if (mode === 'rdp') {
          for (const id of ['lang','theme']) {
            el(id).value = id === 'lang' ? 'zh' : 'dark'
            el(id).dispatchEvent(new Event('change'))
          }
          el('hostName').value = info.name
          el('server').value = ''
          el('transport').value = 'tcp'
          const consoleMode = info.protocol === 'vmconnect'
          el('gateway').value = consoleMode ? 'console.invalid:3389' : `vm-${info.ticket.slice(0,10)}.invalid:3389`
          el('extra').value = ''
          el('user').value = consoleMode ? 'console' : (login?.username || 'Administrator')
          el('gateway').dispatchEvent(new Event('change'))
          if (consoleMode) el('fs').checked = false
          if (consoleMode || login?.password) {
            queueMicrotask(() => oqz.start(login?.password || ''))
          } else update('login')
        } else if (mode === 'ssh') {
          status('正在加载终端…')
          await import('./ssh/ssh.mjs')
          await window.sshApp.ready
          update('desktop')
        } else {
          const [{default:RFB}, {encodingName}] = await Promise.all([import('/vnc/rfb.js'), import('/vnc/encodings.js')])
          rfb = new RFB(el('oq-screen'),`wss://${location.host}/api/v1/remote/socket`)
          // On touch devices noVNC draws a separate cursor, but our gesture
          // plane receives all pointer events. Mirror the bitmap and hotspot.
          const changeCursor = rfb._cursor.change
          rfb._cursor.change = function (rgba, x, y, width, height) {
            changeCursor.call(this, rgba, x, y, width, height)
            if (width && height && this._canvas.isConnected) {
              this._target.style.cursor = `url("${this._canvas.toDataURL()}") ${x} ${y}, default`
            }
          }
          // Count completed framebuffer updates and the encodings actually received.
          const handleRect = rfb._handleDataRect, flip = rfb._display.flip
          let frames = 0, codec = ''
          rfb._handleDataRect = function () {
            const complete = handleRect.call(this)
            if (complete) codec = encodingName(this._FBU.encoding)
            return complete
          }
          rfb._display.flip = function (...args) {
            const result = flip.apply(this, args)
            frames++
            return result
          }
          oqz.metrics = () => ({ frames, codec, decoder: 'noVNC · 浏览器画布' })
          rfb.addEventListener('connect',()=>update('desktop'))
          rfb.scaleViewport = false
          rfb.focusOnClick = false
          rfb.addEventListener('securityfailure',()=>status('PVE 控制台认证失败，请重新打开',true))
        }
        resolve()
      } catch(e) {
        status(e.message,true)
        reject(e)
      }
    }))
  }
  oqz.ready.catch(()=>{})
  async function authorize(key, renew) {
    if (!/^[\w-]{43}$/.test(key)) throw Error('请从云主机的远程登录入口打开新连接')
    const headers = {Authorization:`Bearer ${key}`}
    if (renew) headers['X-Remote-Resume'] = '1'
    const res = await fetch('/api/v1/remote/prepare', {method:'POST',cache:'no-store',headers})
    const info = await res.json().catch(()=>({}))
    if (!res.ok) {
      if (renew && res.status === 503) continuation = key
      if (res.status === 403) continuation = ''
      throw Error(info.error || '连接授权失败')
    }
    if ((info.protocol === 'vmconnect' ? 'rdp' : info.protocol) !== mode) throw Error('实例连接类型不匹配')
    continuation = info.resume || ''
    if (used) delete info.login
    oqz.info = info
    return info
  }
  document.addEventListener('visibilitychange',()=>{
    if (document.hidden) { hiddenAt = Date.now(); clearTimeout(retryTimer); return }
    if (pendingRetry) retry(pendingRetry.message, pendingRetry.path)
    else if (liveSince && (!connected || (mode !== 'ssh' && active?.ws?.readyState !== 1) || (hiddenAt && Date.now()-hiddenAt > 70000))) retry()
    hiddenAt = 0
  })
  window.addEventListener('online',()=>{if (pendingRetry) retry(pendingRetry.message, pendingRetry.path); else if (liveSince && !connected) retry()})
  window.addEventListener('pageshow',e=>{if(e.persisted)retry()})
  window.addEventListener('pagehide',closeTransport)

  document.addEventListener('pointerdown', () => oqz.wakeAudio?.(), {once:true})
})()
