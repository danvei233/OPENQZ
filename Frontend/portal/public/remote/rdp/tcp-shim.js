// Direct TCP for Isolated Web Apps.
//
// Emscripten's socket layer (src/lib/libsockfs.js) "connects" a TCP socket by
// calling `new WebSocket("ws://host:port", ["binary"])` and then only uses:
// binaryType, url, readyState + the instance constants CONNECTING/OPEN/CLOSING/
// CLOSED, onopen/onmessage/onclose/onerror, send(ArrayBuffer) and close().
// This class offers exactly that surface on top of the Direct Sockets API
// (TCPSocket), so FreeRDP connects straight to the RDP server: no gateway.
// It is installed only when the page runs as an IWA and direct mode is chosen.
"use strict";

// "ws://host:port[/…]" → [host, port]. SOCKFS writes an IPv6 address without brackets
// ("ws://fd00::5:3388"): the port is after the last colon (the old pattern took "fd00:" and 5).
function socketAddress(url) {
  const m = /^wss?:\/\/([^/]+):(\d{1,5})(?:\/.*)?$/.exec(String(url));
  if (!m) throw new SyntaxError("bad socket url " + url);
  return [m[1].replace(/^\[(.*)\]$/, "$1"), Number(m[2])];
}

class DirectTcpWebSocket {
  static CONNECTING = 0; static OPEN = 1; static CLOSING = 2; static CLOSED = 3;

  constructor(url) {
    Object.assign(this, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 });
    this.url = url;
    this.readyState = this.CONNECTING;
    this.binaryType = "arraybuffer";
    this.protocol = "binary";
    this.bufferedAmount = 0;
    this.freerdpTransport = "TCP";   // FreeRDP's name for it in its stats (the client's SOCKFS hook reads it)
    this.onopen = this.onmessage = this.onclose = this.onerror = null;
    const [host, port] = socketAddress(url);
    this._open(host, port);
  }

  async _open(host, port) {
    try {
      this._socket = new TCPSocket(host, port, { noDelay: true });
      const { readable, writable } = await this._socket.opened;
      this._writer = writable.getWriter();
      this.readyState = this.OPEN;
      this.onopen?.({ type: "open" });
      const reader = readable.getReader();
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        // copy into a plain ArrayBuffer, which is what SOCKFS expects in event.data
        window.freerdpNet.rx += value.byteLength;
        this.onmessage?.({ data: value.slice().buffer });
      }
    } catch (e) {
      const msg = `[tcp-shim] ${host}:${port}: ${e?.name ?? "Error"}: ${e?.message ?? e}`;
      console.error(msg, e);
      if (typeof log === "function") log(msg);   // also show it in the page's Log box
      this.onerror?.({ type: "error", error: e });
    }
    this._finish();
  }

  send(data) {
    if (this.readyState !== this.OPEN) return;
    const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
    window.freerdpNet.tx += bytes.byteLength;
    this._writer.write(bytes.slice()).catch((e) => { console.error("[tcp-shim] write", e); this.close(); });
  }

  close() {
    if (this.readyState >= this.CLOSING) return;
    this.readyState = this.CLOSING;
    this._socket?.close().catch(() => {});
  }

  _finish() {
    if (this.readyState === this.CLOSED) return;
    this.readyState = this.CLOSED;
    this.onclose?.({ type: "close", code: 1000 });
  }
}

// Direct UDP for Isolated Web Apps (item 1 B.1, 2026-12-12): FreeRDP's RDP-UDP (MS-RDPEUDP) and QUIC
// open a UDP socket with socket(SOCK_DGRAM) + connect(), which SOCKFS turns into the very same
// `new WebSocket("ws://host:port")` as a TCP connect; one message is then one datagram, both ways.
// Only SOCKFS knows which it is, so the client's link adds a --post-js that wraps
// SOCKFS.websocket_sock_ops.createPeer and sets globalThis.freerdpSockfsPeer = { type: "dgram" |
// "stream", addr, port } while it runs (agreed with the FreeRDP/kit side): "dgram" here means UDP.
// A client without that hook never says "dgram": everything stays TCP, as before.
const SOCKFS_PORT_MARKER = [255, 255, 255, 255, 112, 111, 114, 116];   // ff ff ff ff "port", then 2 bytes
function isPortMarker(bytes) {
  return bytes.length === 10 && SOCKFS_PORT_MARKER.every((b, i) => bytes[i] === b);
}

class DirectUdpWebSocket {
  static CONNECTING = 0; static OPEN = 1; static CLOSING = 2; static CLOSED = 3;

  constructor(url) {
    Object.assign(this, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 });
    this.url = url;
    this.readyState = this.CONNECTING;
    this.binaryType = "arraybuffer";
    this.protocol = "binary";
    this.bufferedAmount = 0;
    this.onopen = this.onmessage = this.onclose = this.onerror = null;
    const [host, port] = socketAddress(url);
    this._open(host, port);
  }

  async _open(host, port) {
    try {
      this._socket = new UDPSocket({ remoteAddress: host, remotePort: port });
      const { readable, writable } = await this._socket.opened;
      this._writer = writable.getWriter();
      this.readyState = this.OPEN;
      if (typeof log === "function") log(`[udp-shim] ${host}:${port}: UDP via Direct Sockets`);
      this.onopen?.({ type: "open" });
      const reader = readable.getReader();
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        const data = value?.data;   // a UDPMessage: { data, remoteAddress, remotePort }
        if (!data) continue;
        window.freerdpNet.rx += data.byteLength;
        this.onmessage?.({ data: data.slice().buffer });
      }
    } catch (e) {
      const msg = `[udp-shim] ${host}:${port}: ${e?.name ?? "Error"}: ${e?.message ?? e}`;
      console.error(msg, e);
      if (typeof log === "function") log(msg);
      this.onerror?.({ type: "error", error: e });
    }
    this._finish();
  }

  send(data) {
    if (this.readyState !== this.OPEN) return;
    const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
    if (isPortMarker(bytes)) return;   // SOCKFS's own emulation note for a bound socket, never a datagram
    window.freerdpNet.tx += bytes.byteLength;
    // one datagram; a full send buffer drops it, as UDP may (RDP-UDP and QUIC resend what matters)
    this._writer.write({ data: bytes.slice() }).catch((e) => { console.error("[udp-shim] write", e); });
  }

  close() {
    if (this.readyState >= this.CLOSING) return;
    this.readyState = this.CLOSING;
    this._socket?.close().catch(() => {});
  }

  _finish() {
    if (this.readyState === this.CLOSED) return;
    this.readyState = this.CLOSED;
    this.onclose?.({ type: "close", code: 1000 });
  }
}

// What SOCKFS opens through Direct Sockets: UDP when its createPeer hook says "dgram" and this app
// has UDPSocket, else TCP (a UDP socket without UDPSocket fails: FreeRDP then goes on over TCP).
function directSocketsClass() {
  const C = function DirectSocket(url, protocols) {
    const peer = globalThis.freerdpSockfsPeer;
    if (peer?.type === "dgram") {
      if (typeof UDPSocket !== "function") throw new Error("no UDPSocket here (Direct Sockets UDP)");
      return new DirectUdpWebSocket(url);
    }
    return new DirectTcpWebSocket(url, protocols);
  };
  Object.assign(C, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 });
  return C;
}

// byte counters for the connection info overlay (both transports add to them)
window.freerdpNet = { rx: 0, tx: 0 };

// True when Direct Sockets are usable here (only inside an Isolated Web App).
window.directSocketsAvailable = typeof TCPSocket === "function";
window.directUdpAvailable = typeof UDPSocket === "function";
// Direct Sockets for FreeRDP: TCP, and UDP for a client that marks its datagram sockets (above)
window.useDirectTcp = () => { window.WebSocket = directSocketsClass(); };
