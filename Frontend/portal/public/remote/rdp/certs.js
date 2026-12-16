// The RDP servers' certificates this browser trusts: FreeRDP's own certificate store, kept by the page.
//
// The client connects with /cert:tofu (vault.js connectionArgs): FreeRDP trusts a server's certificate
// the first time it meets it and writes it to its store, <config>/server/<host>_<port>.pem
// (certificate_store.c). In the browser that store is the runtime's in-memory file system, new for
// every connection, so the page keeps the files in localStorage, puts them back before main() and
// takes the new ones FreeRDP wrote (a first use) during the session.
// With ",deny" FreeRDP refuses a CHANGED certificate by itself, before any login (tls.c: tofu decides a
// first use, deny a changed one): the page then stops with the trusted and the presented fingerprints
// and an explicit choice (app.js). FreeRDP's own dialog is not used: in the browser a click on its
// buttons left the page's main thread spinning (2026-12-07). A host with a pinned SHA-256 (Advanced,
// or a ready link) connects with /cert:deny,fingerprint:sha256:<pin>: that certificate only, no first
// use. Until 20261207 the page passed /cert:ignore on every path, and a machine between the gateway
// and the server saw the login unnoticed.
(function (root) {
  "use strict";
  const KEY = "freerdp-web-certs";
  const DIR = "/config/freerdp/server";
  // a file of FreeRDP's store: no path, a .pem
  const fileName = (n) => typeof n === "string" && /^[^/\\]+\.pem$/.test(n) && n !== ".pem";
  function load(storage) {
    try {
      const v = JSON.parse(storage.getItem(KEY));
      return v && typeof v === "object" && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).filter(([n, p]) => fileName(n) && typeof p === "string")) : {};
    } catch (e) { return {}; }
  }
  function save(storage, all) { try { storage.setItem(KEY, JSON.stringify(all)); return true; } catch (e) { return false; } }
  // the store's file for a server address, as FreeRDP names it (certificate_data.c: the host name in
  // lower case, "_", the port): "Host.example:3388" -> "host.example_3388.pem"; no port: 3389,
  // FreeRDP's own default port when /v: names none (the page always names one)
  function fileFor(address) {
    const m = /^\[([^\]]+)\](?::(\d+))?$/.exec(address) || /^([^:]+)(?::(\d+))?$/.exec(address);
    return m ? `${m[1].toLowerCase()}_${m[2] || 3389}.pem` : null;
  }
  // before main(): the kept certificates into the client's store; the count. A server with a pin
  // gets none: a kept certificate would be trusted beside the pin (FreeRDP checks its store too)
  function put(FS, storage, except = null) {
    const all = load(storage);
    FS.mkdirTree(DIR);
    let n = 0;
    for (const [name, pem] of Object.entries(all)) if (name !== except) { FS.writeFile(DIR + "/" + name, pem); n++; }
    return n;
  }
  // during the session: what FreeRDP wrote that is new or changed, kept; [[name, pem], ...]
  function take(FS, storage) {
    let names;
    try { names = FS.readdir(DIR); } catch (e) { return []; }
    const all = load(storage), got = [];
    for (const name of names) {
      if (!fileName(name)) continue;
      let pem;
      try { pem = FS.readFile(DIR + "/" + name, { encoding: "utf8" }); } catch (e) { continue; }
      if (!/-----BEGIN CERTIFICATE-----/.test(pem) || all[name] === pem) continue;
      all[name] = pem; got.push([name, pem]);
    }
    if (got.length) save(storage, all);
    return got;
  }
  // the server's address as the store names it: "127.0.0.1_43490.pem" -> "127.0.0.1:43490"
  const address = (name) => name.replace(/\.pem$/, "").replace(/_(\d+)$/, ":$1");
  // SHA-256 of the certificate (DER), as FreeRDP prints it (aa:bb:...)
  async function fingerprint(pem, subtle = root.crypto?.subtle) {
    const b64 = pem.replace(/-----[^-]+-----/g, "").replace(/\s+/g, "");
    const der = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
    const hash = new Uint8Array(await subtle.digest("SHA-256", der));
    return [...hash].map((x) => x.toString(16).padStart(2, "0")).join(":");
  }
  // forget one server's kept certificate (its trust moves to a pin)
  function forget(storage, name) {
    const all = load(storage);
    if (!(name in all)) return false;
    delete all[name]; return save(storage, all);
  }
  // a kept certificate moves to another name of the store (from -> to), when "to" has none yet:
  // a host whose connections now go by its server's own address (hosts.js, version 3) keeps the
  // trust it had under the old one (20261212: FreeRDP's /v: was the gateway, 127.0.0.1:3390 for
  // every WebTransport host). true when it moved
  function move(storage, from, to) {
    const all = load(storage);
    if (!fileName(from) || !fileName(to) || from === to || !(from in all) || to in all) return false;
    all[to] = all[from]; delete all[from];
    return save(storage, all);
  }
  // a pasted SHA-256: 64 hex digits, colons and spaces allowed -> lower-case hex; "" -> ""; else null
  function pinHex(text) {
    const t = String(text ?? "").trim();
    if (!t) return "";
    const h = t.replace(/^sha-?256[:=]?/i, "").replace(/[\s:]/g, "").toLowerCase();
    return /^[0-9a-f]{64}$/.test(h) ? h : null;
  }
  const colons = (hex) => hex.match(/../g).join(":");
  // FreeRDP's /cert: value for a host: its pin only, or trust on first use with a change refused
  const certArg = (pin) => (pin ? "/cert:deny,fingerprint:sha256:" + pin : "/cert:tofu,deny");
  // FreeRDP refused the server's certificate (the connection's log lines): what it said, else null
  // Only FreeRDP's own lines count (their function in brackets): the certificate's names are logged
  // too (verify_cb "CN = …"), and those are the server's text.
  function refusal(lines) {
    if (!lines.some((l) => /\[tls_verify_certificate\]: No certificate stored, automatically denying/.test(l))) return null;
    const fp = lines.map((l) => /\[tls_print_(?:new_)?certificate_(?:warn|error)\]: The fingerprint for the host key sent by the remote host is ([0-9a-fA-F:]+)$/.exec(l)).find(Boolean);
    const file = lines.map((l) => /\[tls_print_(?:new_)?certificate_(?:warn|error)\]: Add correct host key in \S*\/([^/\s]+\.pem) to get rid/.exec(l)).find(Boolean);
    // tls_print_certificate_error: a certificate was kept for this server and this one differs;
    // tls_print_new_certificate_warn: none was kept (a host with a pin). Their banners say the reverse.
    const changed = lines.some((l) => /\[tls_print_certificate_error\]/.test(l));
    return { presented: fp ? pinHex(fp[1]) : null, name: file ? file[1] : null, changed };
  }
  const api = { KEY, DIR, load, put, take, forget, move, fileFor, address, fingerprint, pinHex, colons, certArg, refusal };
  root.FreeRDPCerts = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})(globalThis);
