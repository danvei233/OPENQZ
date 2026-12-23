import type { EndpointDocs,ConfigField,SidebarEntry,WebPage } from "./model";
export type Route = { method: string; path: string; enabled: boolean; docs?:EndpointDocs };
export type Plugin = { id: string | number; package: string; name: string; version: string; author: string; description: string; types: string[]; dependencies: Record<string, string>; routes: Route[]; functions: {name: string; input: unknown; output: unknown; docs?:EndpointDocs}[]; status: string; error?: string; enabled: boolean; project_url?:string; license?:string; logo_digest?:string; config_schema?:ConfigField[]; web?:WebPage; web_pages?:WebPage[]; sidebar?:SidebarEntry[]; web_revision?:string };
export const pluginPages = (plugin: Plugin): WebPage[] => plugin.web_pages ?? (plugin.web ? [plugin.web] : []);
export type Log = {time: string; package: string; level: string; message: string};
export type Host = {debug: boolean; platform: string; version?: string};
export const desktop = !!document.querySelector('meta[name="openqz-desktop"][content="local"]');
export const panelBase = desktop ? "/panel" : location.pathname.replace(/\/+$|\/index\.html$/g, "");
function sessionHeaders(): Record<string,string> { return {}; }

export class APIError extends Error {
  constructor(message:string, public readonly field?:string, public readonly reason?:string){super(message);}
}

const reads = new Map<string, {until:number; value:Promise<unknown>}>();
export function clearReadCache() { reads.clear(); }

export function request<T>(path: string, method = "GET", data?: unknown): Promise<T> {
  const ttl = method === "GET" && path !== "/api/v1/logs" && path !== "/api/v1/system-update" ? 3000 : 0;
  const key = path;
  if (!ttl) {
    if (method !== "GET") clearReadCache();
    return fetchRequest<T>(path, method, data);
  }
  const saved = reads.get(key);
  if (saved && saved.until > Date.now()) return saved.value as Promise<T>;
  const value = fetchRequest<T>(path, method, data);
  reads.set(key, {until:Date.now()+ttl, value});
  void value.catch(()=>{if(reads.get(key)?.value===value)reads.delete(key);});
  return value;
}

async function fetchRequest<T>(path: string, method = "GET", data?: unknown): Promise<T> {
  const response = await fetch(panelBase + path, {
    method, credentials: "same-origin", cache: "no-store", redirect: "error",
    headers: {...(path.startsWith("/api/v1/") ? sessionHeaders() : {}), ...(data === undefined ? {} : { "Content-Type": "application/json" })},
    body: data === undefined ? undefined : JSON.stringify(data)
  });
  const raw = await response.text();
  let value;
  try { value = raw ? JSON.parse(raw) : undefined; } catch {
    if (!response.ok) throw new Error("请求失败（HTTP " + response.status + "）");
    throw new Error("服务返回了无效的 JSON");
  }
  if (!response.ok) throw new APIError(value?.error || "请求失败（HTTP " + response.status + "）",value?.field,value?.reason);
  return value;
}

export const api = <T>(path: string, method = "GET", value?: unknown) => request<T>("/api/v1/" + path, method, value);
export const pluginPath = (p: Plugin, endpoint: string) => "plugins/" + encodeURIComponent(p.package) + "/" + endpoint;
export const errText = (e: unknown) => e instanceof Error ? e.message : String(e);
export function running(p: Pick<Plugin, "status">) { return /^(running|active|ready|started|online|loaded)$/i.test(p.status); }
export function stateLabel(p: Pick<Plugin, "status" | "enabled" | "error">) {
  if (p.status === "blocked") return "等待依赖";
  if (p.error || /^(failed|error|crashed)$/i.test(p.status)) return "故障";
  if (running(p)) return "运行中";
  const labels: Record<string,string> = { stopped:"已停止", disabled:"已停用", starting:"启动中", pending:"等待中", blocked:"等待依赖", discovered:"已发现", installed:"已安装" };
  return labels[(p.status || "").toLowerCase()] || (p.status || (p.enabled ? "已启用" : "已停用"));
}

export async function startSession() { }

// Reads the server's named SSE logs over fetch so both the cookie and origin's
// session proof are sent, including when reconnecting. Frames may span chunks.
export async function readLogStream(signal:AbortSignal, connected:()=>void, log:(l:Log)=>void) {
  let seen = new Set<string>();
  connected();
  while (!signal.aborted) {
    const rows = await api<Log[]>("logs");
    for (const row of rows) {
      const key = JSON.stringify(row);
      if (!seen.has(key)) log(row);
      seen.add(key);
    }
    if (seen.size > 5000) seen = new Set(rows.map(row => JSON.stringify(row)));
    await new Promise<void>(resolve => {
      const timer = window.setTimeout(resolve, 3000);
      signal.addEventListener("abort", () => { window.clearTimeout(timer); resolve(); }, {once:true});
    });
  }
}
