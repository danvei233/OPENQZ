import { Box, ChevronRight, Cpu, Server } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { type Host, type Plugin, running } from "./api";
import { Chip } from "./Shell";

function StackArt(){
  return <svg className="stack-art" aria-hidden="true" viewBox="0 0 240 82" fill="none">
  <defs><pattern id="mesh" width="12" height="12" patternUnits="userSpaceOnUse"><circle cx="1" cy="1" r=".8" fill="currentColor" opacity=".28"/></pattern></defs>
  <rect width="240" height="82" fill="url(#mesh)"/>
  <g stroke="currentColor" strokeWidth="1.2"><path d="m0 67 42-23 36 19 42-22 43 23 46-26 31 17M0 31l50 28 70-36 61 34 59-32" strokeDasharray="3 4" opacity=".44"/>
  {[52,40,28].map((y,i)=><g key={y}><path d={`M80 ${y}l40-21 40 21-40 21Z`} fill={["var(--surface)","var(--edge)","var(--panel)"][i]}/><path d={`M80 ${y}v5l40 21v-5Z`} fill="var(--surface)"/><path d={`M160 ${y}v5l-40 21v-5Z`} fill="var(--panel)"/></g>)}<path d="m111 29 9-5 9 5-9 5Z"/></g></svg>;
}
export function Overview({host,plugins,open,showPlugins}:{host:Host|null;plugins:Plugin[];open:(pkg:string)=>void;showPlugins:()=>void}){
  return <aside className="context">
    <section className="panel kernel"><div className="panel-head"><span className="panel-title"><Cpu size={17}/>内核运行环境</span></div><StackArt/>
      <dl><div><dt>内核版本</dt><dd>{host?.version?"v"+host.version:"—"}</dd></div><div><dt>宿主平台</dt><dd>{host?.platform??"—"}</dd></div><div><dt>运行插件</dt><dd>{host?plugins.filter(running).length+" / "+plugins.length:"—"}</dd></div></dl></section>
    <section className="panel"><div className="panel-head"><span className="panel-title"><Box size={17}/>插件概览</span><Badge variant="secondary">{plugins.length}</Badge></div>
      <div className="roster">{plugins.slice(0,5).map(p=><button key={p.package} onClick={()=>open(p.package)}><span className="pkg-icon">{p.package==="core"?<Server size={16}/>:<Box size={16}/>}</span><div><strong>{p.name||p.package}</strong><small>{p.package}</small></div><Chip p={p}/></button>)}</div>
      <button className="panel-link" onClick={showPlugins}>管理所有插件<ChevronRight size={15}/></button></section>
  </aside>;
}
