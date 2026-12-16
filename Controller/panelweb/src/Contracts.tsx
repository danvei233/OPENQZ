import { useEffect, useState, type FormEvent } from "react";
import { ArrowUpRight, Braces, ChevronRight, FileCheck2, Pencil, Plus, Route, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { api, errText, stateLabel, type Plugin } from "./api";
import type { EndpointDocs, PluginTab } from "./model";
import "./contracts.css";

type ProtoSignature = { method: string; sha256: string };
type ProtoInputField = { name: string; json_name: string; kind: string; repeated?: boolean; map?: boolean; required: boolean };
type ContractRoute = { method: string; path: string; docs?: EndpointDocs; proto?: ProtoSignature; input_location?: string; required_fields?: string[] };
type Provider = Pick<Plugin, "package" | "name" | "status" | "enabled">;
type Contract = {
  name: string;
  description?: string;
  prefix?: string;
  routes: ContractRoute[] | null;
  functions: string[] | null;
  proto_descriptor?: string;
  proto_functions?: Record<string, ProtoSignature>;
  input_schemas?: Record<string, ProtoInputField[]>;
  unique: boolean;
  built_in: boolean;
  route_prefix: string;
  active_provider?: string;
  providers: Provider[];
};
type Editor = { mode: "edit"; contract?: Contract } | { mode: "delete"; contract: Contract };
const contractPath = (name: string) => "contracts/" + encodeURIComponent(name);
const lines = (text: string) => text.split(/\r?\n/).map(line => line.trim()).filter(Boolean);

function ContractEditor({ editor, close, saved }: {
  editor: Editor; close: () => void; saved: (name?: string) => Promise<void>;
}) {
  const { contract } = editor;
  const [name, setName] = useState(contract?.name ?? "");
  const [description, setDescription] = useState(contract?.description ?? "");
  const [prefix, setPrefix] = useState(contract?.prefix ?? "");
  const [unique, setUnique] = useState(contract?.unique ?? true);
  const [routes, setRoutes] = useState(contract?.routes?.map(r => `${r.method} ${r.path}`).join("\n") ?? "");
  const [routeRules, setRouteRules] = useState<Record<string, { location: string; required: string[] }>>(() =>
    Object.fromEntries((contract?.routes ?? []).filter(route => route.proto).map(route => [
      `${route.method} ${route.path}`,
      { location: route.input_location || "body", required: route.required_fields ?? [] },
    ]))
  );
  const [functions, setFunctions] = useState(contract?.functions?.join("\n") ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const deleting = editor.mode === "delete";
  async function submit(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      if (deleting) {
        await api(contractPath(name), "DELETE");
        await saved();
        return;
      }
      const requiredRoutes = lines(routes).map(line => {
        const match = /^([A-Z]+)\s+(\/\S*)$/.exec(line);
        if (!match) throw new Error(`路由格式有误：${line}。请填写 HTTP 方法和路径，例如 GET /vms。`);
        const [, method, path] = match;
        const previous = contract?.routes?.find(r => r.method === method && r.path === path);
        if (!previous?.proto) return previous ?? { method, path };
        const rule = routeRules[`${method} ${path}`] ?? { location: previous.input_location || "body", required: previous.required_fields ?? [] };
        return { ...previous, input_location: rule.location, required_fields: rule.required };
      });
      const requiredFunctions = lines(functions);
      const protoFunctions = Object.fromEntries(
        Object.entries(contract?.proto_functions ?? {}).filter(([fn]) => requiredFunctions.includes(fn))
      );
      await api(contractPath(name), "PUT", {
        name, description, prefix, unique, routes: requiredRoutes, functions: requiredFunctions,
        proto_descriptor: contract?.proto_descriptor, proto_functions: protoFunctions,
      });
      await saved(name);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
    }
  }
  return <Sheet open onOpenChange={open => { if (!open && !busy) close(); }}>
    <SheetContent className="contract-editor" showCloseButton={!busy}>
      <SheetHeader>
        <SheetTitle>{deleting ? "删除契约" : contract ? "编辑契约" : "新建契约"}</SheetTitle>
        <SheetDescription>{deleting
          ? `将移除 ${name} 的契约定义。`
          : "插件在清单里声明契约名称，并注册这里要求的路由和函数。"}</SheetDescription>
      </SheetHeader>
      <form onSubmit={submit}>
        <div className="contract-editor-fields">
          {!deleting && <>
            <label htmlFor="contract-name">契约名称</label>
            <Input id="contract-name" required readOnly={!!contract} value={name} onChange={e => setName(e.target.value)}
              pattern="[A-Za-z][A-Za-z0-9_.\-]{0,95}" placeholder="vm_manager" />
            <label htmlFor="contract-description">说明</label>
            <Textarea id="contract-description" rows={2} value={description} onChange={e => setDescription(e.target.value)} />
            <div className="contract-mode">
              <div><label htmlFor="contract-unique">独占实现</label>
                <p className="muted" id="contract-unique-help">{unique ? "只允许启用一个实现，按路由清单转发。" : "允许多个实现同时启用，路由按插件访问。"}</p>
              </div>
              <Switch id="contract-unique" aria-describedby="contract-unique-help" checked={unique} onCheckedChange={setUnique} />
            </div>
            {unique && <>
              <label htmlFor="contract-prefix">路由前缀</label>
              <Input id="contract-prefix" value={prefix} onChange={e => setPrefix(e.target.value)} placeholder={"/c/" + (name || "vm_manager")} />
              <p className="muted">留空时使用 /c/ 加契约名称。</p>
            </>}
            <label htmlFor="contract-routes">必需路由</label>
            <Textarea id="contract-routes" rows={4} spellCheck={false} value={routes} onChange={e => setRoutes(e.target.value)} placeholder={"GET /vms\nPOST /vms/:id/power"} />
            <p className="muted">每行一条，使用「HTTP 方法 + 插件路由路径」。</p>
            {!!contract?.routes?.some(route => route.proto) && <section className="contract-proto-editor" aria-label="Protobuf 输入规则">
              <h3>Protobuf 输入规则</h3>
              <p className="muted">必填字段由内核在转发前检查；未选中的字段可省略。</p>
              {contract.routes.filter(route => route.proto).map(route => {
                const key = `${route.method} ${route.path}`;
                const schema = contract.input_schemas?.[key] ?? [];
                const rule = routeRules[key] ?? { location: route.input_location || "body", required: route.required_fields ?? [] };
                return <div className="contract-proto-route" key={key}>
                  <header><Badge variant="outline">{route.method}</Badge><code>{route.path}</code></header>
                  <label>输入位置</label>
                  <NativeSelect value={rule.location} onChange={event => setRouteRules(current => ({
                    ...current, [key]: { ...rule, location: event.target.value },
                  }))}>
                    <NativeSelectOption value="body" disabled={route.method !== "POST"}>JSON 正文{route.method !== "POST" ? "（仅 POST）" : ""}</NativeSelectOption>
                    <NativeSelectOption value="query">URL query</NativeSelectOption>
                  </NativeSelect>
                  {schema.map(field => {
                    const required = rule.required.includes(field.name);
                    return <div className="contract-proto-field" key={field.name}>
                      <div><code>{field.json_name}</code><small>{field.kind}{field.repeated ? " · repeated" : field.map ? " · map" : ""}</small></div>
                      <span>必填</span>
                      <Switch aria-label={`${field.json_name} 必填`} checked={required} onCheckedChange={checked => setRouteRules(current => {
                        const next = current[key] ?? rule;
                        const values = new Set(next.required);
                        if (checked) values.add(field.name); else values.delete(field.name);
                        return { ...current, [key]: { ...next, required: [...values] } };
                      })} />
                    </div>;
                  })}
                </div>;
              })}
            </section>}
            <label htmlFor="contract-functions">必需函数</label>
            <Textarea id="contract-functions" rows={3} spellCheck={false} value={functions} onChange={e => setFunctions(e.target.value)} placeholder={"list_vms\npower_vm"} />
            <p className="muted">每行填写一个注册函数名。</p>
          </>}
          {error && <p className="warning" role="alert">{error}</p>}
        </div>
        <SheetFooter>
          <Button type="submit" variant={deleting ? "destructive" : "default"} disabled={busy}>{deleting ? "确认删除" : "保存契约"}</Button>
          <Button type="button" variant="outline" onClick={close} disabled={busy}>取消</Button>
        </SheetFooter>
      </form>
    </SheetContent>
  </Sheet>;
}

export function Contracts({ selected, select, openPlugin, plugins, refreshPlugins, revision }: {
  selected?: string; select: (name?: string) => void; openPlugin: (pkg: string, tab?: PluginTab) => void;
  plugins: Plugin[]; refreshPlugins: () => Promise<void>; revision: number;
}) {
  const [contracts, setContracts] = useState<Contract[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [feedback, setFeedback] = useState<{error?: boolean; text: string}>();
  const [editor, setEditor] = useState<Editor>();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    api<Contract[]>("contracts")
      .then(value => { if (live) { setContracts(value); setLoadError(""); } })
      .catch(e => { if (live) setLoadError(errText(e)); })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [revision, plugins]);
  const current = selected ? contracts.find(c => c.name === selected) : contracts[0];
  const active = current?.providers.find(p => p.package === current.active_provider);
  const reserved = current?.unique ? active ?? current.providers.find(p => p.enabled) : undefined;
  async function updateCatalog() {
    const [updated] = await Promise.all([api<Contract[]>("contracts"), refreshPlugins()]);
    setContracts(updated);
  }
  async function saved(name?: string) {
    setEditor(undefined);
    select(name);
    setFeedback({ text: name ? "契约已保存" : "契约已删除" });
    try { await updateCatalog(); }
    catch (e) { setLoadError(errText(e)); }
  }
  async function changeProvider(provider: Provider, enabled: boolean) {
    if (!enabled && plugins.some(p => p.enabled && Object.hasOwn(p.dependencies ?? {}, provider.package))) {
      openPlugin(provider.package, "stop");
      return;
    }
    setBusy(true);
    setFeedback(undefined);
    try {
      await api(`plugins/${encodeURIComponent(provider.package)}/state`, "PUT", { enabled, cascade: false });
      await updateCatalog();
      setFeedback({ text: `${provider.name || provider.package}${enabled ? "已启用" : "已停用"}` });
    } catch (e) {
      setFeedback({ error: true, text: errText(e) });
    } finally { setBusy(false); }
  }
  return <div className="contract-workspace motion-panel">
    <aside className="panel contract-list" aria-label="契约列表">
      <header><h2>契约 <Badge variant="secondary">{contracts.length}</Badge></h2>
        <Button size="sm" variant="outline" onClick={() => setEditor({ mode: "edit" })}><Plus size={15} />新建</Button>
      </header>
      {contracts.map(c => <button key={c.name} type="button" aria-current={current?.name === c.name ? "page" : undefined}
        onClick={() => { setFeedback(undefined); select(c.name); }}>
        <FileCheck2 size={17} /><span><strong>{c.name}</strong><small>{c.providers.length} 个实现</small></span><ChevronRight size={15} />
      </button>)}
    </aside>
    <div className="contract-main">
      {loadError && <p className="warning" role="alert">{loadError}</p>}
      {feedback && <p className={feedback.error ? "warning" : "feedback"} role={feedback.error ? "alert" : "status"}>{feedback.text}</p>}
      {current ? <div key={current.name} className="contract-detail motion-panel">
        <section className="panel contract-summary">
          <header className="contract-title">
            <div><h2>{current.name}</h2><Badge variant="secondary">{current.built_in ? "基础契约" : current.unique ? "独占实现" : "多实现"}</Badge></div>
            {!current.built_in && <div>
              <Button size="sm" variant="outline" onClick={() => setEditor({ mode: "edit", contract: current })}><Pencil size={14} />编辑</Button>
              <Button size="icon-sm" variant="ghost" aria-label="删除契约" title={current.providers.length ? "先移除声明此契约的插件包" : "删除契约"}
                disabled={current.providers.length > 0} onClick={() => setEditor({ mode: "delete", contract: current })}><Trash2 size={15} /></Button>
            </div>}
          </header>
          {current.description && <p className="contract-description">{current.description}</p>}
          {current.proto_descriptor && <p className="muted">Protobuf 描述符 <code>{current.proto_descriptor}</code></p>}
          {current.unique ? <dl className="contract-meta">
            <div><dt>路由前缀</dt><dd><code>{current.route_prefix}</code></dd></div>
            <div><dt>当前实现</dt><dd>{active ? <button type="button" onClick={() => openPlugin(active.package, "overview")}>{active.name || active.package}<ArrowUpRight size={13} /></button>
              : reserved ? `${reserved.name || reserved.package}（已启用，当前离线）` : "等待启用"}</dd></div>
          </dl> : !current.built_in && <p className="muted">可同时启用多个实现，HTTP 请求按插件路径访问。</p>}
        </section>
        <div className="contract-requirements">
          <section className="panel contract-section">
            <h3><Route size={16} />必需路由</h3>
            {!!current.routes?.length ? <ul>{current.routes.map(r => <li key={r.method + r.path}>
              <Badge variant="outline">{r.method}</Badge><code>{current.route_prefix + r.path}</code>
              {r.proto && <Badge variant="secondary" title={r.proto.method}>Protobuf</Badge>}
              {r.proto && <Badge variant="outline">{(r.input_location || "body") === "query" ? "URL query" : "JSON 正文"}</Badge>}
              {!!r.required_fields?.length && <small className="muted">必填：{r.required_fields.join(", ")}</small>}
            </li>)}</ul> : <p className="muted">此契约未声明 HTTP 路由。</p>}
          </section>
          <section className="panel contract-section">
            <h3><Braces size={16} />必需函数</h3>
            {!!current.functions?.length ? <ul>{current.functions.map(fn => <li key={fn}>
              <code>{fn}</code>{current.proto_functions?.[fn] && <Badge variant="secondary" title={current.proto_functions[fn].method}>Protobuf</Badge>}
            </li>)}</ul>
              : <p className="muted">此契约未声明函数。</p>}
          </section>
        </div>
        <section className="panel contract-section">
          <h3>实现插件 <Badge variant="secondary">{current.providers.length}</Badge></h3>
          {current.providers.length ? <ul className="contract-providers">{current.providers.map(provider => {
            const isActive = provider.package === current.active_provider;
            const taken = reserved && reserved.package !== provider.package;
            return <li key={provider.package}>
              <button className="contract-provider-name" type="button" onClick={() => openPlugin(provider.package, "overview")}>
                <strong>{provider.name || provider.package}</strong><code>{provider.package}</code>
              </button>
              <Badge variant={isActive ? "default" : "secondary"}>{isActive ? "当前实现" : stateLabel(provider)}</Badge>
              {provider.package !== "core" && <div className="contract-provider-actions">
                {provider.enabled && <Button variant="outline" size="sm" disabled={busy} onClick={() => void changeProvider(provider, false)}>停用</Button>}
                {provider.status !== "running" && <Button size="sm" disabled={busy || !!taken || provider.status === "invalid"}
                  title={taken ? `先停用 ${reserved.package}` : undefined} onClick={() => void changeProvider(provider, true)}>{provider.enabled ? "重试" : "启用"}</Button>}
              </div>}
            </li>;
          })}</ul> : <p className="muted">安装在清单中声明了 <code>{current.name}</code> 的插件后，扫描插件即可在这里看到它。</p>}
        </section>
      </div> : <div className="panel empty">{loading ? "正在读取契约…" : "请选择一份契约。"}</div>}
    </div>
    {editor && <ContractEditor editor={editor} close={() => setEditor(undefined)} saved={saved} />}
  </div>;
}
