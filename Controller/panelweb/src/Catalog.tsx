import { Table, TableHeader, TableRow, TableHead, TableCell, TableBody } from "@/components/ui/table";
import { useEffect, useState } from "react";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Search, ChevronRight, Braces, Route } from "lucide-react";
import { api, errText } from "./api";
import { EndpointReference } from "./Documentation";
import type { EndpointDocs } from "./model";

type Capability={package:string;available:boolean;contract?:string;name?:string;method?:string;path?:string;input?:string;output?:string;docs?:EndpointDocs};
export function Catalog({kind,open,revision}:{kind:"routes"|"functions";open:(pkg:string)=>void;revision:number}){
  const [rows,setRows]=useState<Capability[]>([]), [error,setError]=useState(""), [search,setSearch]=useState(""), [busy,setBusy]=useState(true);
  useEffect(()=>{let live=true; setBusy(true);setError("");api<Capability[]>(kind).then(v=>{if(live)setRows(v??[]);}).catch(e=>{if(live)setError(errText(e));}).finally(()=>{if(live)setBusy(false);});return()=>{live=false;};},[kind,revision]);
  const visible=rows.filter(r=>[r.method,r.path,r.name,r.package,r.contract].join(" ").toLowerCase().includes(search.trim().toLowerCase()));
  const routes=kind==="routes", Icon=routes?Route:Braces;
  return <section className="panel directory"><div className="panel-head"><span className="panel-title"><Icon size={17}/>{routes?"注册接口":"导出函数"} <Badge variant="secondary">{rows.length}</Badge></span><Input aria-label="搜索能力" placeholder="按名称或包名搜索" value={search} onChange={e=>setSearch(e.target.value)}/></div>
  {error?<p className="warning" role="alert">{error}</p>:<div className="table-scroll"><Table><TableHeader><TableRow><TableHead>{routes?"方法 / 路径":"名称"}</TableHead><TableHead>所属插件</TableHead><TableHead>状态</TableHead></TableRow></TableHeader><TableBody>{visible.map(r=><TableRow key={[r.package,r.method,r.path,r.name].join(":")}><TableCell className="capability-cell">{routes?<><Badge variant="secondary" className="method-badge">{r.method}</Badge> <code>{r.path}</code></>:<strong>{r.name}</strong>}{(r.docs||r.input||r.output)&&<EndpointReference docs={r.docs} input={r.input} output={r.output}/>}</TableCell><TableCell><button className="capability-owner" onClick={()=>open(r.package)}>{r.package}<ChevronRight size={13}/></button></TableCell><TableCell><Badge variant="secondary" className={r.available?"good-badge":""}>{r.available?"可调用":"未开放"}</Badge></TableCell></TableRow>)}</TableBody></Table>
  {!visible.length&&<p className="empty">{busy?"正在读取目录…":search?"没有匹配的记录。":"尚无声明的能力。"}</p>}</div>}</section>;
}
