const root = document.getElementById("plugin-root");
const { entry, module: moduleName, origin } = root.dataset;
const nonce = location.hash.slice(1);
const protocol = "openice-ui-v1";
const pending = new Map();
const send = (type, data) => parent.postMessage({ protocol, nonce, type, ...data }, origin);
let nextID = 0;

function el(tag, value) {
  const node = document.createElement(tag);
  if (value != null) node.textContent = typeof value === "object" ? JSON.stringify(value) : String(value);
  return node;
}
const ui = Object.freeze({
  card(title, content) {
    const node = el("section");
    node.className = "ice-card";
    node.append(el("h2", title), content instanceof Node ? content : el("p", content));
    return node;
  },
  show(fields) {
    const dl = el("dl");
    for (const [key, value] of Object.entries(fields)) {
      const row = el("div");
      row.append(el("dt", key), el("dd", value)); dl.append(row);
    }
    return dl;
  },
  table(headers, rows) {
    const table = el("table");
    const header = table.createTHead().insertRow();
    for (const text of headers) header.append(el("th", text));
    const body = table.createTBody();
    for (const row of rows) {
      const tr = body.insertRow();
      for (const value of row) tr.append(el("td", value));
    }
    return table;
  }
});

function call(functionName, input = null) {
  if (parent === window || !nonce) return Promise.reject(new Error("Plugin host is unavailable"));
  if (pending.size >= 4) return Promise.reject(new Error("请求较多，请稍后刷新"));
  return new Promise((resolve, reject) => {
    const id = ++nextID;
    const timer = setTimeout(() => { pending.delete(id); reject(new Error("请求超时，可刷新核对执行状态")); }, 40000);
    pending.set(id, { resolve, reject, timer });
    try {
      send("call", { id, function: functionName, input });
    } catch (err) {
      clearTimeout(timer);
      pending.delete(id);
      reject(err);
    }
  });
}
addEventListener("message", event => {
  const data = event.data;
  if (event.source !== parent || event.origin !== origin || data?.protocol !== protocol || data.nonce !== nonce) return;
  if (data.type === "theme") document.documentElement.dataset.theme = data.theme === "light" ? "light" : "dark";
  if (data.type !== "result") return;
  const task = pending.get(data.id);
  if (!task) return;
  clearTimeout(task.timer); pending.delete(data.id);
  if (data.error) task.reject(new Error(data.error)); else task.resolve(data.result);
});

async function load() {
  if (parent === window || !/^[a-f0-9-]{36}$/.test(nonce)) throw new Error("请从 OPENICE 的插件页面打开");
  send("ready", {});
  const remote = await import(new URL(entry, location.href).href);
  if (typeof remote.get !== "function" || typeof remote.init !== "function") throw new Error("无效的 Module Federation 容器");
  await remote.init({});
  const factory = await remote.get(moduleName);
  const value = await factory();
  const mount = value?.mount ?? value?.default?.mount ?? value?.default ?? value;
  if (typeof mount !== "function") throw new Error("插件页面应导出 mount(root, api)");
  root.replaceChildren();
  const mounted = mount(root, Object.freeze({ ui, call, navigate: page => send("navigate", { page }) }));
  send("mounted", {});
  await mounted;
}
try {
  await load();
} catch (err) {
  root.replaceChildren(el("h2", "插件页面加载失败"), el("p", err instanceof Error ? err.message : "运行时错误"));
  send("mounted", {});
}
