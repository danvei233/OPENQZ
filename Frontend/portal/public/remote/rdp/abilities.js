// What each end can, and the pair in use: Info's "This server can", "This browser can", "Live"
// and "Server screens", in the SDL client's own words (FreeRDP client/SDL/SDL3/sdl_overlay_model.cpp:
// parseAbilities, abilityRows, livePair, silentServer, parseScreens, screenRows), so the overlay and
// the page say the same thing.
//
// The server tells it over FreeRDP's statistics channel (FreeRDP::Advanced::Stats, /astats, on by
// default in the SDL client); the web client exports it with the other counters (client-stats.js):
//   strings  SERVER_ABILITIES  "HEVC 4:4:4 10-bit: Kvazaar (software); AV1 4:2:0 8-bit: libaom (software, off)"
//            SERVER_SCREENS    "1: 2560x1440 at 0,0 (primary, shared); 2: 1920x1080 at 2560,0"
//            SERVER_ENCODER_CODEC "AV1", SERVER_ENCODER "libaom", SERVER_CONNECTION_ID
//   numbers  SERVER_ABILITIES_UPDATES, SERVER_SCREENS_UPDATES (0: not told), SERVER_SCREENS_LIST,
//            SERVER_ENCODER_CHROMA (420 / 444), _BIT_DEPTH, _HARDWARE (0 unknown, 1 no, 2 yes),
//            SERVER_GFX_PERIODS (the server's reports), SERVER_PICK_LIST, SERVER_PICK_RESULT
// A client without these names (older than FreeRDP 20261202) gives undefined: every reader here
// then gives null, and the rows hide.
//
// This browser's side is the page's own knowledge, not FreeRDP's flags: H.264 and HEVC decode
// through WebCodecs where the browser says it does (isConfigSupported, as the client asks it), AV1
// through WebCodecs with dav1d in the page as the fallback, AV2 through libavm in the page. AV1 and
// AV2 decode 8 bits only (FreeRDP's av1.c refuses more); HEVC has a form per depth.
(function (root) {
  "use strict";
  // every text through tr(key, english, vars): the page's language for Info, English for the
  // console (EN), a log for people who debug
  const t = (key, text, vars) => root.FreeRDPi18n?.t(key, text, vars) ?? text;
  const EN = (key, text) => text;
  const CHROMA = { "4:2:0": 420, "4:4:4": 444 }, DEPTH = { "8-bit": 8, "10-bit": 10 };
  // the server's list: [{ codec, chroma, depth, backend, hardware, off }], entries it can't read left
  // out ("<codec> <chroma> <depth>: <backend> (<hardware>[, off])"; names carry no ';', '(' or ')')
  function parseAbilities(list) {
    const out = [];
    for (const raw of String(list ?? "").split(";")) {
      const entry = raw.trim(), colon = entry.indexOf(": "), open = entry.lastIndexOf(" (");
      if (colon < 0 || open < colon || !entry.endsWith(")")) continue;
      const f = entry.slice(0, colon).split(" ").filter(Boolean);
      if (f.length !== 3 || !(f[1] in CHROMA) || !(f[2] in DEPTH)) continue;
      let paren = entry.slice(open + 2, -1), off = false;
      if (paren.endsWith(", off")) { off = true; paren = paren.slice(0, -5); } else if (paren === "off") { off = true; paren = ""; }
      out.push({ codec: f[0], chroma: CHROMA[f[1]], depth: DEPTH[f[2]], backend: entry.slice(colon + 2, open).trim(), hardware: paren, off });
    }
    return out;
  }
  const formatText = (codec, chroma, depth) => codec + (chroma === 444 ? " 4:4:4" : chroma === 420 ? " 4:2:0" : "") + (depth ? ` ${depth}-bit` : "");
  // where a coder runs, as the server says it ("software", "hardware"), in tr's language
  // (its own words: "info.software" is about decoding)
  const runsText = (h, tr) => (h === "software" ? tr("abilities.software", "software") : h === "hardware" ? tr("abilities.hardware", "hardware") : h);
  // "Kvazaar (software)", "Kvazaar (software, off)" (the server's settings don't offer it),
  // "Kvazaar" when where it runs is not known, "unknown" with no name
  // The brackets and the comma in them are the language's own (the product owner, 2026-12-03:
  // full-width in Chinese and Japanese, "libaom（软件）", "Kvazaar（硬件，已关闭）")
  const backendText = (backend, hardware, off, tr = t) => {
    const parts = [hardware ? runsText(hardware, tr) : "", off ? tr("abilities.off", "off") : ""].filter(Boolean);
    const name = backend || tr("abilities.unknown", "unknown");
    if (!parts.length) return name;
    const how = parts.join(tr("abilities.join", ", "));
    return tr("abilities.backend", `${name} (${how})`, { backend: name, how });
  };
  // "AV1 4:4:4 8-bit: libaom (software)", the server's own form
  const abilityText = (a, tr = t) => formatText(a.codec, a.chroma, a.depth) + (a.backend || a.hardware || a.off ? ": " + backendText(a.backend, a.hardware, a.off, tr) : "");
  // a server's _HARDWARE number: 0 unknown, 1 no, 2 yes
  const hardwareText = (v) => (v === 1 ? "software" : v === 2 ? "hardware" : "");
  const canDecode = (browser, a) => browser.some((b) => b.codec === a.codec && b.chroma === a.chroma && (!b.depth || b.depth === a.depth));

  // the server told its list (an empty one too); null for a client without the names
  const told = (now) => (now?.SERVER_ABILITIES_UPDATES === undefined ? null : now.SERVER_ABILITIES_UPDATES > 0);
  // how long a server without the statistics channel gets before the page says so (the overlay's
  // abilitiesWaitSeconds)
  const WAIT_SECONDS = 10;
  // "" while it may still tell, else why it is clear that it does not
  function silentServer(now, strs, seconds, tr = t) {
    if (told(now) !== false) return "";
    // its statistics channel is up and reported: its list would have come first
    if ((now.SERVER_GFX_PERIODS ?? 0) > 0) return tr("abilities.silent", "this server doesn't tell its abilities");
    // no statistics channel after WAIT_SECONDS: an older FreeRDP server, or another one (xrdp)
    if (!strs?.SERVER_CONNECTION_ID && seconds >= WAIT_SECONDS) return tr("abilities.silentNoChannel", "this server doesn't tell its abilities (no statistics channel)");
    return "";
  }

  // This browser: env = { decodes(codecString) -> true/false/null, hardware(codecString) -> true/false/null,
  // av2: the client has libavm }. A row per codec × colour × depth: { codec, chroma, depth, decoder }
  const H264 = "avc1.640028", AV1 = { 420: "av01.0.13M.08", 444: "av01.1.13M.08" };
  const HEVC = { "420/8": "hvc1.1.6.L93.B0", "420/10": "hvc1.2.4.L93.B0", "444/8": "hvc1.4.10.L120.9E.08", "444/10": "hvc1.4.10.L120.9C.08" };
  // "WebCodecs (hardware, as the browser reports)": the browser's answer to
  // isConfigSupported(prefer-hardware), not a decoder it names (the product owner, 2026-11-26)
  const webCodecs = (hw, tr = t) => {
    const how = hw === true ? tr("info.hardwareReported", "hardware, as the browser reports") : hw === false ? tr("info.software", "software") : tr("info.checking", "checking…");
    return tr("abilities.webcodecs", `WebCodecs (${how})`, { how });
  };
  const dav1d = (tr = t) => tr("abilities.dav1d", "dav1d (software, in this page)");
  const libavm = (tr = t) => tr("abilities.libavm", "libavm (software, in this page)");
  // decoder(tr) gives the text in tr's language. The browser answers later (isConfigSupported):
  // pending is true while an answer is still out, and the list may still grow
  function browserCan(env) {
    const out = [], add = (codec, chroma, depth, decoder) => out.push({ codec, chroma, depth, decoder });
    const asked = [H264, ...Object.values(HEVC), ...Object.values(AV1)];
    out.pending = asked.some((c) => env.decodes(c) === null) || asked.some((c) => env.decodes(c) && env.hardware(c) === null);
    if (env.decodes(H264)) for (const chroma of [420, 444]) add("H.264", chroma, 8, (tr) => webCodecs(env.hardware(H264), tr));
    for (const [form, codec] of Object.entries(HEVC)) {
      const [chroma, depth] = form.split("/").map(Number);
      if (env.decodes(codec)) add("HEVC", chroma, depth, (tr) => webCodecs(env.hardware(codec), tr));
    }
    // AV1: WebCodecs where the browser says so, and dav1d in the page always (the fallback)
    for (const chroma of [420, 444])
      add("AV1", chroma, 8, env.decodes(AV1[chroma]) ? (tr) => webCodecs(env.hardware(AV1[chroma]), tr) + tr("abilities.join", ", ") + tr("abilities.dav1dFallback", "dav1d as the fallback") : dav1d);
    if (env.av2) for (const chroma of [420, 444]) add("AV2", chroma, 8, libavm);
    return out;
  }
  const browserText = (b, tr = t) => `${formatText(b.codec, b.chroma, b.depth)}: ${b.decoder(tr)}`;

  // what the browser decoded the server's codec with, by FreeRDP's own counters: null before a try.
  // decoderOf(codec, chroma, tr, depth) is the page's word for the decoder in use (WebCodecs, dav1d,
  // libavm), in tr's language
  function decodedWith(now, codec, chroma, decoderOf, tr) {
    const id = codec === "H.264" ? (chroma === 420 ? "AVC420" : (tries(now, "AVC444v2") > tries(now, "AVC444") ? "AVC444v2" : "AVC444"))
      : codec === "HEVC" ? (chroma === 444 ? "HEVC444" : "HEVC420") : codec === "AV1" || codec === "AV2" ? "AV1" : "";
    if (!id || !tries(now, id)) return null;
    return decoderOf(codec, chroma, tr, now?.SERVER_ENCODER_BIT_DEPTH ?? 8);
  }
  const tries = (now, id) => ["PICTURES", "FAILED", "NO_PICTURE"].reduce((n, s) => n + (now?.[`RDPGFX_CODECID_${id}_${s}`] ?? 0), 0);
  // "AV1 4:4:4 8-bit: libaom (software) » dav1d (software, in this page)"; "" until the server named
  // its encoder
  function livePair(now, strs, decoderOf, arrow = "»", tr = t) {
    const codec = strs?.SERVER_ENCODER_CODEC;
    if (!codec) return "";
    const chroma = now?.SERVER_ENCODER_CHROMA ?? 0;
    const decoded = decodedWith(now, codec, chroma, decoderOf, tr);
    return formatText(codec, chroma, now?.SERVER_ENCODER_BIT_DEPTH ?? 0) + ": " +
      backendText(strs.SERVER_ENCODER, hardwareText(now?.SERVER_ENCODER_HARDWARE ?? 0), false, tr) + ` ${arrow} ` +
      (decoded ?? tr("info.surfaceNone", "no picture yet"));
  }
  // the pair once a picture was decoded with it (the log's rule)
  const livePairDecoded = (now, strs, decoderOf) => !!strs?.SERVER_ENCODER_CODEC &&
    decodedWith(now, strs.SERVER_ENCODER_CODEC, now?.SERVER_ENCODER_CHROMA ?? 0, decoderOf, EN) !== null;

  // the server's screens: [{ number, width, height, left, top, primary, shared }]
  function parseScreens(list) {
    const out = [];
    for (const raw of String(list ?? "").split(";")) {
      const m = /^(\d+): (\d+)x(\d+) at (-?\d+),(-?\d+)( \((primary, shared|primary|shared)\))?$/.exec(raw.trim());
      if (!m || +m[1] < 1 || +m[1] > 16) continue;
      out.push({ number: +m[1], width: +m[2], height: +m[3], left: +m[4], top: +m[5], primary: /primary/.test(m[7] ?? ""), shared: /shared/.test(m[7] ?? "") });
    }
    return out;
  }
  // the answer to a pick of screens (ASTATS_PICK_*), the overlay's words
  const pickResultText = (r, tr = t) => [tr("screens.pickDone", "done"), tr("screens.pickChanged", "the list changed, asking again"),
    tr("screens.pickNoSuch", "no such screen"), tr("screens.pickLimit", "over the server's /monitors limit"),
    tr("screens.pickCannot", "this server can't change its screens live"), tr("screens.pickShared", "another session shares this picture")][r]
    ?? tr("screens.pickRefused", `refused (${r})`, { n: r });

  // W0: what the page has of the server, for the page and for a driver (window.freerdpWeb.server):
  // null for a client without the names
  function server(now, strs) {
    if (now?.SERVER_ABILITIES_UPDATES === undefined) return null;
    return {
      abilities: told(now) ? parseAbilities(strs?.SERVER_ABILITIES) : null,
      screens: (now.SERVER_SCREENS_UPDATES ?? 0) > 0 ? parseScreens(strs?.SERVER_SCREENS) : null,
      screensList: now.SERVER_SCREENS_LIST ?? 0,
      encoder: strs?.SERVER_ENCODER_CODEC ? { codec: strs.SERVER_ENCODER_CODEC, backend: strs.SERVER_ENCODER || "", chroma: now.SERVER_ENCODER_CHROMA ?? 0,
        depth: now.SERVER_ENCODER_BIT_DEPTH ?? 0, hardware: now.SERVER_ENCODER_HARDWARE === 2 ? true : now.SERVER_ENCODER_HARDWARE === 1 ? false : null } : null,
      pick: now.SERVER_PICK_LIST ? { list: now.SERVER_PICK_LIST, result: now.SERVER_PICK_RESULT ?? 0 } : null,
    };
  }

  // Info's rows, [label, value] (a value of several lines: "\n" between them); none for a client
  // without the names. seconds: since the session came up
  function rows(now, strs, { browser, decoderOf, seconds = 0 }) {
    if (now?.SERVER_ABILITIES_UPDATES === undefined) return [];
    const out = [];
    const live = livePair(now, strs, decoderOf);
    if (live) out.push([t("abilities.live", "Live"), live]);
    const can = t("abilities.serverCan", "This server can");
    if (!told(now)) {
      const silent = silentServer(now, strs, seconds);
      if (silent) out.push([can, silent]);
    } else {
      const list = parseAbilities(strs?.SERVER_ABILITIES);
      out.push([can, list.length ? list.map((a) => abilityText(a) + (canDecode(browser, a) ? "" : " · " + t("abilities.notBrowser", "not this browser"))).join("\n")
        : t("abilities.noVideo", "no video codec")]);
    }
    out.push([t("abilities.browserCan", "This browser can"), browser.length ? browser.map((b) => browserText(b)).join("\n") : t("abilities.noVideo", "no video codec")]);
    if ((now.SERVER_SCREENS_UPDATES ?? 0) > 0) {
      const screens = parseScreens(strs?.SERVER_SCREENS);
      out.push([t("abilities.serverScreens", "Server screens"), screens.length ? screens.map((s) => `${s.number}: ${s.width} × ${s.height} ` +
        t("abilities.at", `at ${s.left},${s.top}`, { x: s.left, y: s.top }) + (s.primary ? " · " + t("abilities.primary", "primary") : "") +
        " · " + (s.shared ? t("abilities.shown", "shown") : t("abilities.notShown", "not shown"))).join("\n") : t("abilities.noneTold", "the server told none")]);
      if (now.SERVER_PICK_LIST) out.push([t("abilities.pick", "Screen pick"), t("abilities.pickValue", `list ${now.SERVER_PICK_LIST}: ${pickResultText(now.SERVER_PICK_RESULT ?? 0)}`,
        { list: now.SERVER_PICK_LIST, result: pickResultText(now.SERVER_PICK_RESULT ?? 0) })]);
    }
    return out;
  }

  // The console's lines, each once per session (the overlay's AbilityLog, the desktop's log): what
  // this browser can, that the server does not tell, the server's lists as the page read them (W0:
  // the page has them, not only FreeRDP's own "server can:" line), and the live pair when it
  // changes, once a picture was decoded with it. English: a log for people who debug.
  function logger() {
    let browser = false, silent = false, abilities = 0, screens = 0, live = "";
    return function lines(now, strs, { browser: can, decoderOf, seconds = 0 }) {
      const out = [];
      if (now?.SERVER_ABILITIES_UPDATES === undefined) return out;
      // the browser's answers come later (isConfigSupported): logged once they are all in
      if (!browser && !can.pending) { out.push("this browser can: " + (can.length ? can.map((b) => browserText(b, EN)).join("; ") : "no video codec")); browser = true; }
      if (!silent) { const s = silentServer(now, strs, seconds, EN); if (s) { out.push(s); silent = true; } }
      if (now.SERVER_ABILITIES_UPDATES > abilities) {
        abilities = now.SERVER_ABILITIES_UPDATES;
        const list = parseAbilities(strs?.SERVER_ABILITIES);
        out.push(`page has the server's abilities (${list.length}): ` + (list.map((a) => abilityText(a, EN)).join("; ") || "no video codec"));
      }
      if ((now.SERVER_SCREENS_UPDATES ?? 0) > screens) {
        screens = now.SERVER_SCREENS_UPDATES;
        const list = parseScreens(strs?.SERVER_SCREENS);
        out.push(`page has the server's screens (list ${now.SERVER_SCREENS_LIST ?? 0}, ${list.length}): ` +
          (list.map((s) => `${s.number}: ${s.width}x${s.height} at ${s.left},${s.top}${s.primary ? " primary" : ""}${s.shared ? " shown" : ""}`).join("; ") || "none"));
      }
      const pair = livePair(now, strs, decoderOf, "→", EN);
      if (pair && pair !== live && livePairDecoded(now, strs, decoderOf) && !pair.endsWith("checking…)")) { out.push("live: " + pair); live = pair; }
      return out;
    };
  }

  // W2: the toolbar's pick of the server's screens, the SDL client's ScreenPicker (sdl_overlay_model.cpp)
  // with its rules: a new list is looked at once; screens are numbered within one list, so a pick
  // names that list's ids (number - 1); after MAX_TRIES picks the next list did not show, stop;
  // "no such screen", "over the limit" and "can't change live" stop; no answer in WAIT_SECONDS: say
  // so. Each call gives English lines for the console; state() is what the menu shows.
  const MAX_TRIES = 3;
  const numbersText = (ns) => ns.join(", ");
  function screenPicker(wanted) {
    wanted = [...new Set(wanted)].sort((a, b) => a - b);
    let list = 0, answered = 0, tries = 0, done = false, stopped = null, waiting = false, sentAt = 0, answersAtSend = 0, noAnswer = false, noList = false;
    return {
      wanted,
      // the newest list: the ids to send (none: no pick) and the lines
      onList(n, screens) {
        const step = { ids: [], lines: [] };
        if (!wanted.length || !n || n === list) return step;
        list = n;
        if (stopped !== null) return step;
        const present = wanted.filter((w) => screens.some((s) => s.number === w)), missing = wanted.filter((w) => !present.includes(w));
        if (missing.length) step.lines.push(`server screens: the server has no screen ${numbersText(missing)} (it has ${screens.length})`);
        if (!present.length) { step.lines.push("server screens: nothing to show, the server's screens stay"); return step; }
        const shared = screens.filter((s) => s.shared).map((s) => s.number).sort((a, b) => a - b);
        if (shared.join() === present.join()) {
          if (!done) step.lines.push(`server screens: showing the server's screens ${numbersText(present)}`);
          done = true; tries = 0; return step;
        }
        done = false;
        if (tries >= MAX_TRIES) {
          if (tries++ === MAX_TRIES) step.lines.push(`server screens: the server did not show ${numbersText(present)} after ${MAX_TRIES} asks, it shows ${shared.length ? numbersText(shared) : "none"}; not asking again`);
          return step;
        }
        tries++;
        step.ids = present.map((p) => p - 1);
        step.lines.push(`server screens: asking for the server's screens ${numbersText(present)} of list ${n} (it shows ${shared.length ? numbersText(shared) : "none"})`);
        return step;
      },
      // the answer (SERVER_PICK_LIST, SERVER_PICK_RESULT), once per pick
      onResult(n, result) {
        if (!wanted.length || !n || n === answered) return [];
        answered = n; waiting = false;
        if (result === 0 || result === 1 || result === 5) return [];
        stopped = result;
        return ["server screens: not asking again: " + pickResultText(result, EN)];
      },
      noteSent(seconds, answers) { waiting = true; noAnswer = false; sentAt = seconds; answersAtSend = answers; },
      onTick(seconds, answers) {
        if (!waiting) return [];
        if (answers !== answersAtSend) { waiting = false; return []; }
        if (seconds < sentAt + WAIT_SECONDS) return [];
        waiting = false; noAnswer = true;
        return [`server screens: the server did not answer the pick of list ${list} in ${WAIT_SECONDS} s (a server that does not take picks)`];
      },
      onNoList(silent) {
        if (!wanted.length || !silent || noList || list) return [];
        noList = true;
        return ["server screens: this server doesn't tell its screens, they stay as they are"];
      },
      // for the menu: "asking", "done", "stopped" (result), "noAnswer", "idle"
      state: () => (stopped !== null ? { state: "stopped", result: stopped } : noAnswer ? { state: "noAnswer" } : done ? { state: "done" } : waiting || tries ? { state: "asking" } : { state: "idle" }),
    };
  }
  // the menu's status line for a picker's state, in the page's language
  function pickStateText(st, tr = t) {
    if (!st) return "";
    if (st.state === "asking") return tr("screens.pickAsking", "asking the server…");
    if (st.state === "noAnswer") return tr("screens.pickNoAnswer", `the server didn't answer within ${WAIT_SECONDS} s; it may not support picking screens`);
    if (st.state === "stopped") { const reason = pickResultText(st.result, tr); return tr("screens.pickStopped", `stopped asking: ${reason}`, { reason }); }
    return "";
  }
  // the ticks after a click on screen n: the screens shown (or wanted), n toggled; null when that
  // would leave none
  function toggled(shown, n) {
    const next = shown.includes(n) ? shown.filter((x) => x !== n) : [...shown, n];
    return next.length ? next.sort((a, b) => a - b) : null;
  }

  const api = { screenPicker, pickStateText, toggled, MAX_TRIES, parseAbilities, parseScreens, abilityText, formatText, canDecode, browserCan, browserText, livePair, silentServer, server, rows, logger,
    pickResultText, webCodecs, dav1d, libavm, WAIT_SECONDS, HEVC, AV1, H264, EN };
  if (typeof module !== "undefined" && module.exports) { module.exports = api; return; }
  root.FreeRDPAbilities = api;
})(typeof window !== "undefined" ? window : globalThis);
