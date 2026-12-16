import { useState } from "react";
import { ArrowLeft,ExternalLink,Power } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { Chip,PluginIcon } from "./Shell";
import { api,errText,pluginPath,type Plugin,type Route } from "./api";
import type { PluginTab } from "./model";
import { EndpointReference,RichText } from "./Documentation";
import { ConfigEditor } from "./ConfigEditor";
import { PluginPages } from "./PluginPages";

export function Inspector({p,catalog,refresh,tab,select,open,openContract,back}:{
  p:Plugin;catalog:Plugin[];refresh:()=>Promise<void>;tab:PluginTab;
  select:(tab:PluginTab,page?:string)=>void;open:(pkg:string,tab?:PluginTab)=>void;openContract:(name:string)=>void;back:()=>void
}){
  const [working,setWorking]=useState(false),[feedback,setFeedback]=useState<{bad:boolean;text:string}|null>(null);
  const core=p.package==="core", active=tab==="stop"?"dependencies":tab;
  const dependants=catalog.filter(x=>x.enabled&&Object.hasOwn(x.dependencies??{},p.package));
  const tabs:[PluginTab,string][]=[["overview","详情"],["config","配置"],["pages","页面"],["routes","路由"],["functions","函数"],["dependencies","依赖"]];
  async function action(fn:()=>Promise<unknown>,label:string,onSuccess?:()=>void) {
    setWorking(true);setFeedback(null);
    try {await fn();await refresh();onSuccess?.();setFeedback({bad:false,text:label});}
    catch(e){setFeedback({bad:true,text:errText(e)});}finally{setWorking(false);}
  }
  function state(enabled:boolean,cascade=false){
    return action(()=>api(pluginPath(p,"state"),"PUT",{enabled,cascade}),enabled?"插件已启用":"插件已停用",()=>{if(cascade)select("dependencies");});
  }
  function route(r:Route){
    return action(()=>api(pluginPath(p,"route"),"PUT",{method:r.method,path:r.path,enabled:!r.enabled}),r.enabled?"路由已关闭":"路由已开启");
  }
  return <>
    <Button className="plugin-back" variant="ghost" size="sm" onClick={back}><ArrowLeft size={15}/>返回插件列表</Button>
    <header className="plugin-hero panel">
      <div className="plugin-hero-main"><PluginIcon plugin={p}/><div><h1>{p.name||p.package}</h1><code>{p.package}</code></div><Chip p={p}/></div>
      {!core&&<div className="plugin-hero-actions">
        <Button variant={p.enabled?"outline":"default"} disabled={working} onClick={()=>{if(p.enabled&&dependants.length)select("stop");else void state(!p.enabled);}}><Power size={15}/>{p.enabled?"停用插件":"启用插件"}</Button>
      </div>}
    </header>
    <nav className="tabs plugin-tabs" aria-label="插件设置导航">{tabs.map(([v,label])=>{
      const selected=active===v;
      return <button key={v} aria-current={selected?"page":undefined} className={selected?"selected":""} onClick={()=>select(v)}>{label}</button>;
    })}</nav>
    {tab==="stop"&&<div className="warning stop-review" role="alert"><strong>联动停用插件</strong><p>运行中的直接依赖方：{dependants.map(d=>d.name||d.package).join("、")}。确认后会停用依赖链。</p><div><Button variant="destructive" size="sm" disabled={working} onClick={()=>void state(false,true)}>确认停用</Button><Button variant="outline" size="sm" onClick={()=>select("dependencies")}>取消</Button></div></div>}
    {feedback&&<div className={feedback.bad?"warning plugin-notice":"feedback plugin-notice"} role={feedback.bad?"alert":"status"}>{feedback.text}</div>}
    <section key={active} className="panel plugin-content motion-panel" aria-label={tabs.find(([v])=>v===active)?.[1]??"插件详情"}>
      {active==="overview"&&<>
        <h2>基本信息</h2>
        <dl className="plugin-properties">
          <div><dt>版本</dt><dd>{p.version||"—"}</dd></div><div><dt>作者</dt><dd>{p.author||"—"}</dd></div>
          <div><dt>实现契约</dt><dd className="plugin-contract-links">{p.types?.length?p.types.map(name=><Button key={name} type="button" variant="secondary" size="xs" onClick={()=>openContract(name)}><code>{name}</code></Button>):"—"}</dd></div><div><dt>许可证</dt><dd>{p.license||"—"}</dd></div>
          <div><dt>项目链接</dt><dd>{p.project_url&&/^https?:\/\//i.test(p.project_url)?<a target="_blank" rel="noopener noreferrer" href={p.project_url}><ExternalLink size={13}/>{p.project_url}</a>:"—"}</dd></div>
        </dl>
        <h2>插件说明</h2><RichText text={p.description||"作者尚未填写说明。"}/>
        {p.error&&<p className="warning">{p.error}</p>}
      </>}
      {active==="config"&&<><h2>插件配置</h2><ConfigEditor key={p.package} plugin={p}/></>}
      {active==="pages"&&<PluginPages plugin={p} open={id=>select("web",id)}/>}
      {active==="dependencies"&&<><h2>依赖插件</h2>{Object.entries(p.dependencies??{}).map(([pkg,version])=><div key={pkg} className="dependency"><button onClick={()=>open(pkg)}>{pkg}</button><code>{version}</code></div>)}{!Object.keys(p.dependencies??{}).length&&<p className="muted">此插件可以独立运行。</p>}</>}
      {active==="routes"&&<><h2>注册路由</h2>{(p.routes??[]).map(r=><article className="endpoint" key={r.method+" "+r.path}><div className="endpoint-title"><span className="verb">{r.method}</span><code>{r.path}</code><Switch aria-label={r.method+" "+r.path} checked={r.enabled} disabled={core||working} onCheckedChange={()=>void route(r)}/></div><EndpointReference docs={r.docs}/></article>)}{!p.routes?.length&&<p className="muted">此插件尚未注册路由。</p>}</>}
      {active==="functions"&&<><h2>导出函数</h2>{(p.functions??[]).map(f=><article className="endpoint" key={f.name}><div className="endpoint-title"><code>{f.name}</code></div><EndpointReference docs={f.docs} input={f.input} output={f.output}/></article>)}{!p.functions?.length&&<p className="muted">此插件尚未导出函数。</p>}</>}
    </section>
  </>;
}
