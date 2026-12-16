import { defineComponent, h, onBeforeUnmount, onMounted, ref } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'

export const RemoteTerminal = defineComponent({
  props: { connect: Function, title: String, controls: Boolean },
  setup(props, { slots }) {
    const pane = ref(null), status = ref('未连接'), running = ref(false)
    const term = new Terminal({ cursorBlink: true, scrollback: 5000, fontSize: 15, theme: { background: '#101419' } })
    const fit = new FitAddon()
    let conn, observer, timer, epoch = 0, chain = Promise.resolve()
    function disconnect(message = '已断开') {
      epoch++
      clearTimeout(timer)
      const old = conn
      conn = null
      running.value = false
      status.value = message
      if (old) old.close().catch(() => {})
    }
    function send(operation) {
      const current = conn
      if (!current) return
      chain = chain.then(() => current === conn && operation(current)).catch(error => {
        if (current === conn) disconnect(error.message)
      })
    }
    async function start() {
      if (running.value) return
      const key = ++epoch
      running.value = true
      status.value = '连接中'
      try {
        const current = await props.connect()
        if (epoch !== key) return await current.close()
        term.reset()
        fit.fit()
        conn = current
        await current.resize(term.rows, term.cols)
        if (key !== epoch) return
        status.value = '已连接'
        term.focus()
        async function read() {
          try {
            const result = await current.read()
            if (key !== epoch) return
            if (result.output) await new Promise(done => term.write(result.output, done))
            if (key !== epoch) return
            if (result.closed) return disconnect()
            timer = setTimeout(read, result.output ? 0 : 65)
          } catch (error) { if (key === epoch) disconnect(error.message) }
        }
        read()
      } catch (error) { if (key === epoch) disconnect(error.message) }
    }
    onMounted(() => {
      term.loadAddon(fit)
      term.open(pane.value)
      term.onData(data => {
        for (const part of data.match(/[\s\S]{1,2048}/gu) || []) send(c => c.write(part))
      })
      term.onResize(({ rows, cols }) => send(c => c.resize(rows, cols)))
      observer = new ResizeObserver(() => { if (pane.value?.clientWidth) fit.fit() })
      observer.observe(pane.value)
      start()
    })
    onBeforeUnmount(() => { disconnect(); observer?.disconnect(); term.dispose() })
    return () => h('section', { style: 'min-width:0;padding:12px' }, [
      slots.toolbar?.({
        status: status.value, running: running.value, connected: !!conn && status.value === '已连接',
        toggle: () => running.value ? disconnect() : start(),
        interrupt: () => { send(c => c.write('\x03')); term.focus() },
        clear: () => { term.clear(); term.focus() },
      }) || h('div', { style: 'display:flex;align-items:center;gap:12px;margin-bottom:12px' }, [
        h('strong', props.title), h('span', { role: 'status' }, status.value),
        h('button', { onClick: () => running.value ? disconnect() : start() }, running.value ? '断开' : '连接'),
        props.controls && h('button', { disabled: !conn, onClick: () => { send(c => c.write('\x03')); term.focus() } }, 'Ctrl+C'),
      ]),
      h('div', { ref: pane, class: 'terminal-pane', style: 'height:clamp(320px,66vh,900px);background:#101419;padding:10px;border-radius:8px;overflow:hidden' }),
    ])
  },
})
