import { useState } from "react";
import { Box, Boxes, CircleDot, CirclePause, Cpu, Search, Settings2, ShieldCheck, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Table,TableHeader,TableHead,TableBody,TableRow,TableCell } from "@/components/ui/table";
import { api,errText,pluginPath,running,type Plugin } from "./api";
import type { PluginTab } from "./model";
import { Chip,PluginIcon } from "./Shell";

type Filter="all"|"active"|"inactive";
const filters=[{key:"all",label:"已安装",Icon:Boxes},{key:"active",label:"运行中",Icon:CircleDot},{key:"inactive",label:"未运行",Icon:CirclePause}] as const;
export function Inventory({plugins,loaded,open,refresh}:{plugins:Plugin[];loaded:boolean;open:(pkg:string,tab?:PluginTab)=>void;refresh:()=>Promise<void>}){
  const [filter,setFilter]=useState<Filter>("all"),[q,search]=useState(""),[working,setWorking]=useState(""),[feedback,setFeedback]=useState("");
  const ok=plugins.filter(running).length, counts={all:plugins.length,active:ok,inactive:plugins.length-ok};
  const rows=plugins.filter(p=>(filter==="all"||(filter==="active")===running(p))&&(p.package+" "+p.name).toLowerCase().includes(q.trim().toLowerCase()));
  async function toggle(p:Plugin){
    if(p.enabled&&plugins.some(other=>other.enabled&&Object.hasOwn(other.dependencies??{},p.package))){open(p.package,"stop");return;}
    setWorking(p.package);setFeedback("");
    try{await api(pluginPath(p,"state"),"PUT",{enabled:!p.enabled,cascade:false});await refresh();setFeedback(p.name+(p.enabled?"已停用":"已启用"));}
    catch(e){setFeedback(errText(e));}finally{setWorking("");}
  }
  return <><div className="stats">{filters.map(({key,label,Icon})=><button key={key} onClick={()=>setFilter(key)} aria-pressed={key===filter} aria-label={"筛选："+label} className={"stat stat-"+key}><span className="stat-heading"><span className="stat-icon"><Icon size={17}/></span>{label}</span><strong>{loaded?counts[key]:"—"}</strong></button>)}</div>
  <section className="panel inventory"><div className="inventory-head"><div><h2>插件列表 <Badge variant="secondary">{rows.length}</Badge></h2></div>
  <label className="finder"><Search size={15}/><Input aria-label="搜索插件" placeholder="搜索名称或包名" value={q} onChange={e=>search(e.target.value)}/>{q&&<button aria-label="清空搜索" onClick={()=>search("")}><X size={14}/></button>}</label></div>
  <Table><TableHeader><TableRow><TableHead>插件名称</TableHead><TableHead className="ver-col">版本</TableHead><TableHead>状态</TableHead><TableHead>启用</TableHead><TableHead className="actions-col">管理</TableHead></TableRow></TableHeader><TableBody>{rows.map(p=><TableRow key={p.package}><TableCell><button className="item-name" onClick={()=>open(p.package)}><PluginIcon plugin={p}/><span><b>{p.name||p.package}</b><code>{p.package}</code></span></button></TableCell><TableCell className="ver-col"><code>{p.version}</code></TableCell><TableCell><Chip p={p}/></TableCell><TableCell>{p.package==="core"?<span className="builtin"><ShieldCheck size={14}/>内置</span>:<Switch aria-label={"启用 "+p.package} checked={p.enabled} disabled={!!working} onCheckedChange={()=>void toggle(p)}/>}</TableCell><TableCell className="actions-col"><Button variant="ghost" size="sm" onClick={()=>open(p.package,p.package==="core"?"overview":"config")} aria-label={"管理 "+p.package}><Settings2 size={15}/><span>{p.package==="core"?"详情":"配置"}</span></Button></TableCell></TableRow>)}</TableBody></Table>
  {!rows.length&&<div className="empty"><Box/><strong>{loaded?"没有匹配的插件":"正在读取插件目录…"}</strong>{loaded&&<span>调整筛选，或扫描 plugin/ 目录。</span>}</div>}
  <div className="inventory-foot"><span>显示 {rows.length} 个插件</span><span>{filter==="all"?"全部状态":filter==="active"?"仅运行中":"仅未运行"}</span></div></section>{feedback&&<div role="status" className="feedback">{feedback}</div>}</>;
}
