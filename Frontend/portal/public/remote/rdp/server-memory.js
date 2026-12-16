// W3: what a server said of itself last time, per saved host: its abilities (what it can encode)
// and its screens, as RDP Kit Client keeps them per saved connection (rdp_kit_client/server_memory.py,
// 20261203.1), with the same rules and words:
// - kept beside the host in the browser's storage (hosts.js "memory"), never with a password;
// - tied to the address it came from: the host's address changed, no memory until the server speaks;
// - the same list on the same day is not written again (no write for each reconnect);
// - a hint, never a block: a codec the server couldn't encode last time stays choosable; a picked
//   screen it no longer has is left out when the session starts (the picker says so in the log).
(function (root) {
  "use strict";
  const A = root.FreeRDPAbilities || require("./abilities.js");
  const t = (key, text, vars) => root.FreeRDPi18n?.t(key, text, vars) ?? text;
  // the server's codec names -> the Video list's rows (options.js VIDEO)
  const CODEC_ROWS = { AV2: "av2", AV1: "av1", HEVC: "hevc", "H.264": "h264" };
  const MAX_TEXT = { abilities: 8192, screens: 2048 };   // FreeRDP's rdpMetrics fields

  // The address a host connects to, FreeRDP's /v: (app.js): with Direct TCP the RDP server; a host
  // that goes by WebTransport (its Server field, the server's mixed port 3388: TCP, UDP and QUIC),
  // that address; else its WebSocket gateway (the xrdp way). Its certificate is kept under it
  // (certs.js), and its memory belongs to it. Until 20261212 /v: was always the gateway.
  // tcp and tcp+udp (until 20261213 "websocket") never try QUIC
  const goesByWebTransport = (h) => !h?.direct && !["tcp", "tcp+udp", "websocket"].includes(h?.transport) && !!String(h?.wtAddress ?? "").trim();
  const addressOf = (h) => String((h?.direct ? h.directHost : goesByWebTransport(h) ? h.wtAddress : h?.host) ?? "").trim();
  // the address a host's memory belongs to: the one Connect uses, lower case
  const serverOf = (h) => addressOf(h).toLowerCase();
  const sameDay = (a, b) => new Date(a).toDateString() === new Date(b).toDateString();

  // the memory of a host for its address now, {} when it has none or it was of another address
  function entry(h) {
    const m = h?.memory;
    return m && typeof m === "object" && m.server === serverOf(h) ? m : {};
  }
  // keep a list the server just told ("abilities" or "screens"): the host's new memory, or null
  // when nothing changed (the same list the same day). Another address starts a new memory
  function remember(h, what, text, now = Date.now()) {
    if (!(what in MAX_TEXT) || typeof text !== "string" || text.length > MAX_TEXT[what]) return null;
    const server = serverOf(h);
    if (!server) return null;
    const old = entry(h), at = old[what + "At"];
    if (old[what] === text && Number.isFinite(at) && sameDay(at, now)) return null;
    return { ...(old.server ? old : { server }), [what]: text, [what + "At"]: now };
  }
  // a stored memory, as hosts.js keeps it: known fields only, of the right types
  function clean(m) {
    if (!m || typeof m !== "object" || typeof m.server !== "string" || !m.server) return null;
    const out = { server: m.server.slice(0, 512) };
    for (const what of Object.keys(MAX_TEXT)) {
      if (typeof m[what] === "string" && m[what].length <= MAX_TEXT[what] && Number.isFinite(m[what + "At"])) {
        out[what] = m[what]; out[what + "At"] = m[what + "At"];
      }
    }
    return out.abilities !== undefined || out.screens !== undefined ? out : null;
  }
  // the screen numbers of a saved pick, once each, 1 to 16, in order
  function pickNumbers(list) {
    const out = [];
    for (const n of Array.isArray(list) ? list : []) if (Number.isInteger(n) && n >= 1 && n <= 16 && !out.includes(n)) out.push(n);
    return out;
  }

  // What the server's list says of a Video row: "could" when it named the codec in the row's colour;
  // "other" (with the colour it has) when only in another; "off" when every entry of it was off;
  // "couldn't" when not named at all; "" for a row the list never names (RemoteFX and its
  // progressive form: every FreeRDP server has them)
  function codecHint(rowId, i444, abilities) {
    const names = Object.keys(CODEC_ROWS).filter((c) => CODEC_ROWS[c] === rowId);
    if (!names.length) return { said: "" };
    const mine = abilities.filter((a) => names.includes(a.codec));
    if (!mine.length) return { said: "couldn't" };
    const on = mine.filter((a) => !a.off);
    if (!on.length) return { said: "off" };
    const want = i444 ? 444 : 420;
    if (on.some((a) => a.chroma === want)) return { said: "could" };
    return { said: "other", colour: on.some((a) => a.chroma === 444) ? "4:4:4" : "4:2:0" };
  }
  function hintText(hint, tr = t) {
    return { could: tr("memory.could", "this server could, last time"),
      other: tr("memory.other", `this server: ${hint.colour} only, last time`, { colour: hint.colour }),
      off: tr("memory.off", "this server had it off, last time"),
      "couldn't": tr("memory.couldnt", "this server couldn't, last time") }[hint.said] ?? "";
  }
  // the same, short, for a list that already says who and when (Automatic's note; the PO's words)
  function shortText(hint, tr = t) {
    return { could: tr("memory.short.could", "could"),
      other: tr("memory.short.only", `${hint.colour} only`, { colour: hint.colour }),
      off: tr("memory.short.off", "off"),
      "couldn't": tr("memory.short.couldnt", "couldn't") }[hint.said] ?? "";
  }
  // Automatic's list: "AV2: could; AV1: could; HEVC: off; H.264: couldn't"
  function autoList(abilities, tr = t) {
    return Object.entries(CODEC_ROWS).map(([codec, id]) =>
      tr("memory.item", `${codec}: ${shortText(codecHint(id, false, abilities), tr)}`, { codec, mark: shortText(codecHint(id, false, abilities), tr) }))
      .join(tr("memory.listSep", "; "));
  }
  // the host's memory for the form: its abilities and screens (parsed), with their dates; null each
  function forForm(h) {
    const e = entry(h);
    return { abilities: typeof e.abilities === "string" ? { list: A.parseAbilities(e.abilities), at: e.abilitiesAt } : null,
      screens: typeof e.screens === "string" ? { list: A.parseScreens(e.screens), at: e.screensAt } : null };
  }
  // the form's ticks under Server screens: one per screen the server told last time, then one per
  // picked number it did not tell (it may come back: kept, and left out when the session starts)
  function screenTicks(screens, pick) {
    const rows = screens.map((s) => ({ number: s.number, text: `${s.number}: ${s.width} × ${s.height}`, primary: s.primary, on: pick.includes(s.number) }));
    for (const n of pick) if (!screens.some((s) => s.number === n)) rows.push({ number: n, missing: true, on: true });
    return rows;
  }
  const dateText = (at, lang) => { try { return new Date(at).toLocaleDateString(lang || undefined, { year: "numeric", month: "short", day: "numeric" }); } catch (e) { return new Date(at).toDateString(); } };

  const api = { CODEC_ROWS, goesByWebTransport, addressOf, serverOf, entry, remember, clean, pickNumbers, codecHint, hintText, shortText, autoList, forForm, screenTicks, dateText };
  if (typeof module !== "undefined" && module.exports) { module.exports = api; return; }
  root.FreeRDPServerMemory = api;
})(typeof globalThis !== "undefined" ? globalThis : this);
