// WebTransport for the RDP connection: the browser reaches the RDP server's QUIC port itself (UDP,
// FreeRDP's shadow server with /quic-web), with no WebSocket gateway in between.
//
// FreeRDP's socket layer (Emscripten's SOCKFS) opens `new WebSocket("ws://host:port", ["binary"])`
// and uses only: binaryType, url, protocol, readyState and the CONNECTING/OPEN/CLOSING/CLOSED
// constants, onopen/onmessage/onclose/onerror, send() and close(); it queues what it sends until
// "open". So this class offers that surface, and FreeRDP never knows: the RDP bytes, FreeRDP's own
// TLS inside them, ride one WebTransport bidirectional stream (the server treats it like TCP).
//
// Which transport (the product owner's rules, 2026-12-06):
//  - automatic (the default): WebTransport when the host has its address and certificate hash,
//    else the gateway at once. WebTransport that fails falls back to the gateway, never silently:
//    at once on a definite failure (no WebTransport in this browser, a refused certificate, a
//    refused request), after 3 s without a session otherwise. The page shows the line
//    "WebTransport: <reason>; using WebSocket", in its status, its Log and Info.
//  - WebTransport only: no fallback; a failure ends the connection with its reason on screen.
//  - WebSocket only: WebTransport is never tried.
// The fallback happens before "open", so FreeRDP has sent nothing yet: the gateway socket gets the
// very URL FreeRDP asked for and takes over.
//
// Certificates: a browser takes a self-signed certificate for WebTransport only when the page
// pins its SHA-256 (serverCertificateHashes), ECDSA P-256 and valid for at most 14 days; the
// server logs the hash ("WebTransport: the browsers' certificate ... SHA-256 <hex>"). A host may
// list several hashes (the next certificate's too). With no hash, "WebTransport only" uses the
// browser's own trust (a server with a certificate from a public CA).
(function (root) {
  "use strict";

  const TIMEOUT_MS = 3000;
  // how long WebTransport waits for the visitor's answer to Chrome's Local Network Access prompt
  // (localAccess, below) before the gateway takes over
  const PROMPT_WAIT_MS = 60000;
  // The transport mode (Boss Cong, 2026-12-13: "a force mode that quic only / tcp+udp / tcp only, easy
  // debug and easy understand it"; the same four words as FreeRDP's /transport): auto (QUIC first, then
  // TCP), quic (WebTransport only), tcp+udp (TCP with FreeRDP's RDP-UDP beside it: the installed app's
  // Direct Sockets), tcp (the gateway's WebSocket or Direct TCP, no UDP). A mode the user names is kept
  // or refused with words, never changed quietly. Until 20261213 a host kept "webtransport" (= quic) or
  // "websocket" (= tcp): modeOf reads those too.
  const MODES = ["auto", "quic", "tcp+udp", "tcp"];
  const OLD_MODES = { webtransport: "quic", websocket: "tcp" };
  const modeOf = (v) => MODES.includes(v) ? v : OLD_MODES[v] ?? "auto";
  // no QUIC tried at all
  const noQuic = (v) => { const m = modeOf(v); return m === "tcp" || m === "tcp+udp"; };
  // The stats panel's Transport row: the mode last, in its own brackets (FreeRDP's contract, release .7:
  // "<name> (forced)", "<name> (auto)", "<name> (auto: <why>)"); t = the page's translator
  function modeShown(name, mode, why, t = (k, s) => s) {
    if (!name || name === "–") return name;
    if (modeOf(mode) !== "auto") return t("info.modeForced", `${name} (forced)`, { name });
    return why ? t("info.modeAutoWhy", `${name} (auto: ${why})`, { name, why }) : t("info.modeAuto", `${name} (auto)`, { name });
  }
  // FreeRDP's refusal of a named mode (release .8, quic-g3 2026-12-13): com.freerdp.core.transport, ERROR,
  // "transport: asked <mode>, refused: <words>" (the same words as rdpMetrics::TransportRefusal), e.g.
  // "TCP + RDP-UDP: the server at h:p offers no RDP-UDP (…)". null, or { mode, words } shown as they are
  function transportRefusal(line) {
    const m = /\[com\.freerdp\.core\.transport\].*?transport: asked (\S+), refused: (.+?)\s*$/.exec(String(line));
    return m ? { mode: m[1], words: m[2] } : null;
  }
  // Which modes this browser can do, and why not: { mode: "" | why }. here: { wt (WebTransport here),
  // wtWhy, udp (Direct Sockets UDP: the installed app) }. A greyed mode says why in the form.
  function modesHere(here) {
    return { auto: "", tcp: "",
      quic: here.wt ? "" : here.wtWhy || "this browser has no WebTransport",
      "tcp+udp": here.udp ? "" : "only in the installed app (Direct Sockets)" };
  }
  // FreeRDP's server ("RDPT"): this machine's QUIC already serves another user's desktop (a browser
  // that is not the owner's, release-20261212.4). The page sees it only when the server ends the
  // session with a CLOSE_WEBTRANSPORT_SESSION capsule carrying it: then WebTransport.closed resolves
  // with { closeCode, reason }. A bare QUIC CONNECTION_CLOSE with the same code shows the page only
  // "Connection lost." (Chromium 133, proof 2026-12-12: ~/scratch/freerdp-comp-web-g9/probe), and a
  // capsule sent in the same flight as the CONNECTION_CLOSE is lost too: the server must wait for it.
  const OTHER_USER = 0x52445054;
  // after a stream error, how long the session's own end (closed, maybe with the server's code) may take
  const CLOSED_WAIT_MS = 300;

  // "ab:cd…, 0123…" → [Uint8Array(32)…]; throws on anything that is not a SHA-256
  function parseHashes(text) {
    const out = [];
    for (const part of String(text || "").split(/[\s,;]+/)) {
      if (!part) continue;
      const hex = part.replace(/:/g, "");
      if (!/^[0-9a-fA-F]{64}$/.test(hex)) throw new Error(`not a SHA-256 hash: ${part.slice(0, 20)}…`);
      out.push(Uint8Array.from(hex.match(/../g), (b) => parseInt(b, 16)));
    }
    return out;
  }

  // "host:port" or "[v6]:port" → "https://host:port/rdp"; throws when it is not that
  function sessionUrl(address) {
    const a = String(address || "").trim();
    const m = /^(\[[0-9a-fA-F:.]+\]|[^\s:/[\]]+):(\d{1,5})$/.exec(a);
    if (!m || Number(m[2]) < 1 || Number(m[2]) > 65535) throw new Error(`not host:port: ${a}`);
    return `https://${m[1]}:${m[2]}/rdp`;
  }

  // What this connection does: null = the gateway as always (nothing to say), or
  // { url, hashes, fallback } for WebTransport, or { fail } for "WebTransport only" that cannot be.
  // The page adds gatewayUrl: where a fallback goes (the gateway's own address, not FreeRDP's /v:).
  // available: the browser has WebTransport here (a secure context); it decides only the fallback.
  function plan(host, available) {
    const mode = modeOf(host?.transport);
    if (mode === "tcp" || mode === "tcp+udp" || host?.direct) return null;
    const address = String(host?.wtAddress || "").trim();
    // no gateway to fall back to (FreeRDP's server alone, as its ready link sets it up: 20261212):
    // Automatic is WebTransport only, a failure says why instead of trying a gateway that is not there
    const explicit = mode === "quic" || (!!address && !String(host?.host || "").trim());
    let hashes = [];
    try { hashes = parseHashes(host?.wtHashes); }
    catch (e) { return explicit ? { fail: e.message } : { skip: e.message }; }
    if (!explicit && (!address || !hashes.length)) return null;   // not set up: the gateway, no wait
    if (!address) return { fail: "no WebTransport address for this host" };
    let url;
    try { url = sessionUrl(address); } catch (e) { return explicit ? { fail: e.message } : { skip: e.message }; }
    if (!available) {
      const why = root.isSecureContext === false ? "this page is not https (no WebTransport here)" : "this browser has no WebTransport";
      return explicit ? { fail: why } : { skip: why };
    }
    return { url, hashes, fallback: !explicit };
  }

  // The installed app (Direct TCP, item 1, 2026-12-12: "installed app, yes"): a Direct host whose server
  // is FreeRDP's (its WebTransport hashes kept, from its ready link or told after a first connection)
  // tries WebTransport first, UDP, to its own address (FreeRDP's port takes TCP, UDP and QUIC together);
  // Direct TCP is the fallback, where the site falls back to a gateway. The same rules as plan(): no
  // hashes in Automatic = Direct TCP at once; WebTransport only = no fallback; WebSocket only (the
  // transport choice) = Direct TCP only. tcp: true marks the fallback as Direct TCP for the page's words.
  function planDirect(host, available) {
    if (!host?.direct) return null;
    const address = String(host.wtAddress || "").trim() || String(host.directHost || "").trim();
    const p = plan({ ...host, direct: false, wtAddress: address, host: String(host.directHost || "").trim() || "direct" }, available);
    return p ? { ...p, tcp: true } : null;
  }

  // Chrome's Local Network Access (2025-): a page from a more public address than the one it connects
  // to asks the visitor first ("… wants to look for and connect to any device on your local
  // network"), and WebTransport waits until Allow; within the 3 s fallback that looked like a dead
  // server (his first WebTransport to his host from the public page, 2026-12-07). Address spaces,
  // as Chrome ranks them: loopback (127/8, ::1, localhost) > local (10/8, 172.16/12, 192.168/16,
  // 169.254/16, fc00::/7, fe80::/10, *.local) > public.
  function addressSpace(host) {
    const h = String(host || "").toLowerCase().replace(/^\[|\]$/g, "");
    if (h === "localhost" || h.endsWith(".localhost") || h === "::1" || /^127\./.test(h)) return "loopback";
    if (/^(10\.|192\.168\.|169\.254\.|172\.(1[6-9]|2\d|3[01])\.)/.test(h) || /^f[cd][0-9a-f]{2}:/.test(h) ||
        /^fe[89ab][0-9a-f]:/.test(h) || h.endsWith(".local")) return "local";
    return "public";
  }
  // Before a WebTransport connection: null (no prompt here: same address space, no WebTransport, or a
  // browser without the permission), or { space, address, state, waitMs } with Chrome's permission
  // state for it: "prompt" (it will ask: wait for the answer), "denied" (blocked in the site's
  // settings) or "granted"
  async function localAccess(host, pageHost, available, perms = root.navigator?.permissions) {
    const p = host?.direct ? planDirect(host, available) : plan(host, available);
    if (!p || p.skip || p.fail || !perms?.query) return null;
    const address = new URL(p.url).hostname.replace(/^\[|\]$/g, "");
    const rank = { public: 0, local: 1, loopback: 2 }, space = addressSpace(address);
    if (rank[space] <= rank[addressSpace(pageHost)]) return null;
    let state = null;
    for (const name of space === "loopback" ? ["loopback-network", "local-network-access"] : ["local-network", "local-network-access"]) {
      try { state = (await perms.query({ name })).state; break; } catch (e) { /* not this name */ }
    }
    return state ? { space, address, state, waitMs: state === "prompt" ? PROMPT_WAIT_MS : null } : null;
  }

  // A WebTransport failure in words people can act on
  function reason(e) {
    const m = String(e?.message || e || "failed");
    if (/certificate|CERT/i.test(m)) return `the server's certificate was refused (is the hash the one in the server's log, and the certificate not older than 14 days?): ${m}`;
    // The browsers do not tell a page why (proof v3, 2026-12-06): Chromium says "Opening handshake
    // failed" for a wrong hash, a refused page and no server alike; Firefox "connection rejected"
    // for a wrong hash and a refused page. So the line names every cause it may be.
    // Behind a session manager, "no answer" is mostly "the server has no session for you yet":
    // the browser does not show the manager's refusal either (the product owner, 2026-12-06).
    if (e?.source === "session" && e?.streamErrorCode == null && /handshake/i.test(m)) return "no answer (the server has no session for you yet?), the server refused this page, or the server's certificate hash doesn't match (the browser doesn't say which)";
    // Firefox says "rejected" for a session manager's refusal too (no session for this user yet; proof v4)
    if (/rejected/i.test(m)) return "the server has no session for you yet, refused this page, or its certificate hash doesn't match (the browser doesn't say which)";
    return m;
  }

  // The server's own word (FreeRDP's SERVER_WEBTRANSPORT, sent after login by a server with
  // /quic-web): "port=3388 host=- sha256=<hex>,<hex>" → { port, host, hashes } (host "" when the
  // server named none), or null for anything else
  function parseTold(text) {
    const m = /^port=(\d{1,5}) host=(\S+) sha256=([0-9a-f]{64}(?:,[0-9a-f]{64}){0,39})$/.exec(String(text || ""));
    if (!m || Number(m[1]) < 1 || Number(m[1]) > 65535) return null;
    const host = m[2] === "-" ? "" : m[2];
    if (host && !/^(\[[0-9a-fA-F:.]+\]|[A-Za-z0-9.-]+)$/.test(host)) return null;
    return { port: Number(m[1]), host, hashes: m[3] };
  }

  const LOOPBACK = /^(localhost\.?|127(?:\.\d{1,3}){3}|\[::1\]|::1)$/i;
  // a host's saved hashes as hex ([] when none or broken); whether they are the told list, in any order
  function hexList(saved) {
    try { return parseHashes(saved).map((h) => Array.from(h, (b) => b.toString(16).padStart(2, "0")).join("")); } catch { return []; }
  }
  function sameList(saved, told) {
    const before = hexList(saved), now = told.split(",");
    return before.length === now.length && now.every((h) => before.includes(h));
  }

  // What a host keeps from it, so the next connect uses WebTransport with nothing typed (the
  // product owner, 2026-12-06): the hashes always (the server knows its certificates); the address
  // when the host has none or the server names one: the server's name, else the gateway's (the name
  // this page reached the server by) with the server's port. A host set to "WebSocket only" or
  // Direct TCP keeps nothing. Returns null (nothing to keep) or { patch, change }: "new" (it had no
  // hashes), "changed" (other hashes), "address" (only the address), "same", "tunnel" (the gateway by a
  // loopback name and the server names no address: the hashes only, no address).
  function learn(host, text, gatewayName) {
    const told = parseTold(text);
    if (!told || !host || noQuic(host.transport)) return null;
    // Direct TCP (the installed app) keeps it too since item 1 (planDirect): its own name is the name
    // the server was reached by, no tunnel in between
    const direct = !!host.direct;
    const gateway = direct ? String(host.directHost || "").trim().replace(/:\d{1,5}$/, "") : String(gatewayName || "").trim();
    const had = String(host.wtAddress || "").trim();
    if (!direct && !told.host && LOOPBACK.test(gateway) && (!had || had === `${gateway}:${told.port}`)) {
      // the gateway is reached by a loopback name: through a tunnel (ssh -L) or on this computer. UDP
      // doesn't cross an SSH tunnel, so its name would make every Automatic connect wait for nothing
      // first (the product owner, 2026-12-06): no address is kept (one kept so before is taken back),
      // only the hashes; a name the server gives (/quic-web-host) or one typed by hand is used.
      // "tunnel" once: while the list is the same, "same"
      const keep = { wtAddress: "", wtHashes: told.hashes };
      return { patch: keep, change: !had && sameList(host.wtHashes, told.hashes) ? "same" : "tunnel" };
    }
    const name = told.host || gateway;
    const address = told.host || !had ? (name ? `${name}:${told.port}` : had) : had;
    if (!address) return null;
    const before = hexList(host.wtHashes);
    const change = !before.length ? "new" : !sameList(host.wtHashes, told.hashes) ? "changed" : address !== had ? "address" : "same";
    return { patch: { wtAddress: address, wtHashes: told.hashes }, change };
  }

  // FreeRDP's own UDP beside TCP (RDP-UDP, the installed app): what one of FreeRDP's log lines says of it
  // (libfreerdp/core multitransport.c, rdpemt.c, rdpudp.c, release-20261212.4, tag core.multitransport at
  // INFO; the page's [udp-shim] lines too). null: nothing about it. { state: "up" }, "trying",
  // "failed" { why } (the session stays on TCP), "declined" { why } (FreeRDP did not try UDP).
  function rdpUdpLine(line) {
    const s = String(line || "");
    if (/RDP-UDP connected|UDP multitransport tunnel (?:is now )?ready/.test(s)) return { state: "up" };
    let m = /(?:UDP multitransport tunnel failed|RDP-UDP connection failed): (.+)$/.exec(s)
      || /\[udp-shim\] [^\s]+: (\w+Error: .+)$/.exec(s);
    if (m) return { state: "failed", why: m[1].trim() };
    if (/UDP tunnel failed, continuing session on TCP/.test(s)) return { state: "failed", why: "" };
    m = /declining (?:lossy )?UDP, (.+)$/.exec(s);
    if (m) return { state: "declined", why: m[1].trim() };
    if (/setting up a reliable UDP tunnel/.test(s)) return { state: "trying" };
    return null;
  }

  // The socket class FreeRDP's SOCKFS constructs. Native: the browser's WebSocket (the gateway, for
  // the fallback). hooks.transport(text) tells the page what is in use, hooks.fallback(reason) and
  // hooks.failed(reason) what happened.
  function socketClass(Native, p, hooks) {
    return class WebTransportSocket extends EventTarget {
      static CONNECTING = 0; static OPEN = 1; static CLOSING = 2; static CLOSED = 3;
      static webTransport = true;

      constructor(url, protocols) {
        super();
        Object.assign(this, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 });
        this.url = String(url);
        this.protocols = protocols;
        this.readyState = this.CONNECTING;
        this.binaryType = "arraybuffer";
        this.protocol = "binary";
        this.extensions = "";
        this.bufferedAmount = 0;
        this._handlers = {};
        for (const type of ["open", "message", "error", "close"])
          this.addEventListener(type, (e) => { this._handlers[type]?.call(this, e); });
        if (p.fail) { setTimeout(() => this._fail(p.fail), 0); return; }
        this._start();
      }
      get onopen() { return this._handlers.open ?? null; } set onopen(f) { this._handlers.open = f; }
      get onmessage() { return this._handlers.message ?? null; } set onmessage(f) { this._handlers.message = f; }
      get onerror() { return this._handlers.error ?? null; } set onerror(f) { this._handlers.error = f; }
      get onclose() { return this._handlers.close ?? null; } set onclose(f) { this._handlers.close = f; }

      async _start() {
        let timer = 0;
        try {
          const options = p.hashes.length ? { serverCertificateHashes: p.hashes.map((value) => ({ algorithm: "sha-256", value })) } : {};
          this._wt = new WebTransport(p.url, options);
          // a failed session rejects both: ready (handled below, unless the 3 s timer won) and closed (handled only
          // once open), so neither is left unhandled (Firefox logged "unhandled rejection" for each refusal, proof v4)
          this._wt.ready.catch(() => {});
          this._wt.closed.catch(() => {});
          const ready = this._wt.ready;
          const wait = p.waitMs || TIMEOUT_MS;   // longer while Chrome asks for the local network (localAccess)
          const late = p.fallback ? new Promise((_, no) => { timer = setTimeout(() => no(new Error(p.waitMs
            ? `no answer within ${wait / 1000} s (Chrome's "local network" question still open, or the server has no session for you yet?)`
            : `no answer within ${wait / 1000} s (the server has no session for you yet?)`)), wait); }) : null;
          await (late ? Promise.race([ready, late]) : ready);
          clearTimeout(timer);
          if (this.readyState !== this.CONNECTING) { this._wt.close(); return; }   // closed meanwhile
          const stream = await this._wt.createBidirectionalStream();
          this._writer = stream.writable.getWriter();
          this._reader = stream.readable.getReader();
        } catch (e) {
          clearTimeout(timer);
          try { this._wt?.close(); } catch (x) { /* never opened */ }
          this._wt = null;
          if (this.readyState !== this.CONNECTING) return;
          if (p.fallback) this._fallback(reason(e)); else this._fail(reason(e));
          return;
        }
        this._wt.closed.then((info) => this._endedBy(info), (e) => this._ended(1006, reason(e)));
        hooks?.transport?.(`WebTransport (${p.url.replace(/^https:\/\/|\/rdp$/g, "")}, UDP)`);
        // what FreeRDP names this connection in its stats (the client's SOCKFS hook reads it after open;
        // agreed with freerdp-comp-wasm-g1, 2026-12-12): English, FreeRDP's own words
        this.freerdpTransport = "WebTransport (QUIC)";
        this.readyState = this.OPEN;
        this.dispatchEvent(new Event("open"));
        this._pump();
      }

      async _pump() {
        try {
          for (;;) {
            const { value, done } = await this._reader.read();
            if (done) break;
            this.dispatchEvent(new MessageEvent("message", { data: value.slice().buffer }));
          }
          if (!(await this._sessionEnd())) this._ended(1000, "the server ended the stream");
        } catch (e) {
          // the stream fails first when the server ends the session ("The session is closed."): its
          // code, if it sent one, comes with closed a moment later
          if (!(await this._sessionEnd())) this._ended(1006, reason(e));
        }
      }

      // the session's own end, if it comes within CLOSED_WAIT_MS: true when it ended the socket
      async _sessionEnd() {
        const wt = this._wt;
        if (!wt) return false;
        const info = await Promise.race([wt.closed.then((i) => ({ i }), () => null),
          new Promise((r) => setTimeout(() => r(null), CLOSED_WAIT_MS))]);
        if (!info) return false;
        this._endedBy(info.i);
        return true;
      }

      // the server ended the session cleanly, maybe with a code
      _endedBy(info) {
        if (this.readyState === this.CLOSED) return;
        if (info?.closeCode === OTHER_USER) {
          hooks?.otherUser?.(String(info.reason || ""));
          return this._ended(1000, "this machine's QUIC is serving another user's desktop");
        }
        this._ended(1000, info?.closeCode ? `the server ended the session (code ${info.closeCode}${info.reason ? ": " + info.reason : ""})` : "the server ended the session");
      }

      // the gateway takes over, before anything was sent
      _fallback(why) {
        hooks?.fallback?.(why);
        const ws = this._ws = new Native(p.gatewayUrl || this.url, this.protocols);
        ws.binaryType = this.binaryType;
        // the fallback is inside this one socket: its name is the fallback's own ("TCP" for Direct TCP in the
        // installed app; nothing for the gateway's real WebSocket, which FreeRDP names "WebSocket" itself)
        ws.onopen = () => { if (this.readyState !== this.CONNECTING) return; this.freerdpTransport = ws.freerdpTransport || "";
          this.readyState = this.OPEN; this.dispatchEvent(new Event("open")); };
        ws.onmessage = (e) => this.dispatchEvent(new MessageEvent("message", { data: e.data }));
        ws.onerror = () => this.dispatchEvent(new Event("error"));
        ws.onclose = (e) => this._closed(e.code, e.reason, e.wasClean);
      }

      _fail(why) {
        hooks?.failed?.(why);
        this.dispatchEvent(new Event("error"));
        this._closed(4001, `WebTransport: ${why}`, false);
      }

      _ended(code, why) {
        if (this.readyState === this.CLOSED) return;
        try { this._wt?.close(); } catch (e) { /* already */ }
        this._closed(code, why, code === 1000);
      }

      _closed(code, why, clean) {
        if (this.readyState === this.CLOSED) return;
        this.readyState = this.CLOSED;
        this.dispatchEvent(new CloseEvent("close", { code, reason: why || "", wasClean: !!clean }));
      }

      send(data) {
        if (this._ws) return this._ws.send(data);
        if (this.readyState !== this.OPEN) return;
        const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
        this._writer.write(bytes.slice()).catch((e) => this._ended(1006, reason(e)));
      }

      // The page or FreeRDP ends it: the WebTransport session is closed, which the server takes as
      // the end of the RDP session at once (no idle timeout).
      close(code, why) {
        if (this._ws) return this._ws.close(code, why);
        if (this.readyState >= this.CLOSING) return;
        this.readyState = this.CLOSING;
        try { this._wt?.close({ closeCode: 0, reason: "" }); } catch (e) { /* not open */ }
        this._closed(1000, why || "closed", true);
      }
    };
  }

  const api = { TIMEOUT_MS, PROMPT_WAIT_MS, MODES, modeOf, noQuic, modeShown, modesHere, transportRefusal, OTHER_USER, rdpUdpLine, parseHashes, sessionUrl, plan, planDirect, addressSpace, localAccess, reason, parseTold, learn, socketClass };
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.FreeRDPWebTransport = api;
})(typeof window !== "undefined" ? window : globalThis);
