import { useEffect, useState } from "react";
import { Info, Save } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { api, APIError, errText, pluginPath, type Plugin } from "./api";
import type { ConfigField } from "./model";
import { RichText } from "./Documentation";

type Data=Record<string,unknown>;
function number(field:ConfigField){ return field.type==="number"||field.type==="integer"; }
function valuesFor(schema:ConfigField[],data:Data):Data{
  const result={...data};
  for(const field of schema){const n=field.name;if(n&&number(field)&&Object.hasOwn(result,n)){result[n]=result[n]===null?"":String(result[n]);}}
  return result;
}
function dataFor(schema:ConfigField[],values:Data):Data{
  const result={...values};
  for(const f of schema){
    const n=f.name;if(!n||!Object.hasOwn(result,n))continue;
    const v=result[n];
    if(number(f)){
      if(typeof v==="string"&&v.trim()===""){delete result[n];continue;}
      if(typeof v!=="string"||!Number.isFinite(Number(v))||(f.type==="integer"&&!Number.isSafeInteger(Number(v))))throw new APIError("请填写有效的数值",n);
      result[n]=Number(v);
    }else if(f.type==="select"&&v===""){delete result[n];}
  }
  return result;
}

export function ConfigEditor({plugin}:{plugin:Plugin}){
  const schema=plugin.config_schema??[];
  const [values,setValues]=useState<Data>({}),[raw,setRaw]=useState(""),[snapshot,remember]=useState<Data|null>(null);
  const [busy,setBusy]=useState(false),[attempt,retry]=useState(0),[status,setStatus]=useState(""),[issue,setIssue]=useState<{field?:string;text:string}|null>(null);
  function load(data:Data){
    setValues(valuesFor(schema,data));setRaw(JSON.stringify(data,null,2));remember(data);
  }
  useEffect(()=>{
    let live=true;
    api<Data>(pluginPath(plugin,"config")).then(data=>{if(live)load(data??{});}).catch(e=>{if(live)setIssue({text:errText(e)});});
    return ()=>{live=false;};
  },[plugin.package,attempt]);
  function change(name:string,value:unknown){setValues(v=>({...v,[name]:value}));setStatus("");if(issue?.field===name)setIssue(null);}
  async function save(){
    setIssue(null);setStatus("");setBusy(true);
    try{
      let data:unknown;
      if(schema.length)data=dataFor(schema,values);
      else {try{data=JSON.parse(raw);}catch{throw Error("JSON 格式有误，请检查引号和括号。");}}
      if(!data||typeof data!=="object"||Array.isArray(data))throw Error("配置应为 JSON 对象。");
      await api(pluginPath(plugin,"config"),"PUT",data);
      load(await api<Data>(pluginPath(plugin,"config")));
      setStatus("配置已保存");
    }catch(e){
      setIssue({field:e instanceof APIError?e.field:undefined,text:e instanceof APIError&&e.reason?e.reason:errText(e)});
    }finally{setBusy(false);}
  }
  if(plugin.package==="core")return <p className="muted">内核配置由启动参数管理。</p>;
  if(!snapshot)return <div role="status">{issue?<>{issue.text} <Button variant="outline" size="sm" onClick={()=>{setIssue(null);retry(n=>n+1);}}>重新读取</Button></>:"正在读取配置…"}</div>;
  const disabled=busy;
  const edited=schema.length?JSON.stringify(values)!==JSON.stringify(valuesFor(schema,snapshot)):raw!==JSON.stringify(snapshot,null,2);
  return <form className="plugin-form" onSubmit={e=>{e.preventDefault();void save();}} noValidate>
    {schema.length?schema.map((f,i)=>{
      if(f.type==="divider")return <hr key={i}/>;
      if(f.type==="section")return <header key={i} className="form-section"><h3>{f.label}</h3>{f.info&&f.show_info!==false&&<RichText text={f.info}/>}</header>;
      const n=f.name!, id="plugin-field-"+n, v=Object.hasOwn(values,n)?values[n]:undefined;
      const value=typeof v==="string"?v:"", error=issue?.field===n?issue.text:undefined;
      const props={id,disabled,required:f.required,"aria-invalid":!!error,"aria-describedby":error?id+"-error":undefined};
      return <div key={n} className="form-field">
        <div className="field-title"><label htmlFor={id}>{f.label||n}{f.required&&<span aria-hidden="true"> *</span>}</label>{f.info&&f.show_info!==false&&<details className="field-info"><summary aria-label={(f.label||n)+"说明"}><Info size={15}/></summary><RichText text={f.info}/></details>}</div>
        {f.type==="textarea"?<Textarea {...props} value={value} onChange={e=>change(n,e.target.value)}/>:
          f.type==="switch"?<Switch {...props} checked={v===true} onCheckedChange={b=>change(n,b)}/>:
          f.type==="select"?<NativeSelect {...props} value={value} onChange={e=>change(n,e.target.value)}><NativeSelectOption value="">请选择</NativeSelectOption>{f.options?.map(o=><NativeSelectOption key={o.value} value={o.value}>{o.label}</NativeSelectOption>)}</NativeSelect>:
          <Input {...props} type={number(f)?"number":f.type==="password"?"password":"text"} step={f.type==="integer"?1:f.type==="number"?"any":undefined} min={f.minimum} max={f.maximum} autoComplete={f.type==="password"?"new-password":undefined} value={value} onChange={e=>change(n,e.target.value)}/>}
        {error&&<div id={id+"-error"} className="field-error" role="alert">{error}</div>}
      </div>;
    }):<div className="form-field"><label htmlFor="raw-plugin-config">JSON 配置</label><Textarea id="raw-plugin-config" className="json" spellCheck={false} value={raw} disabled={busy} onChange={e=>setRaw(e.target.value)}/></div>}
    {issue&&!issue.field&&<div className="warning" role="alert">{issue.text}</div>}
    {status&&<div className="feedback" role="status">{status}</div>}
    <div className="form-actions"><Button type="button" variant="outline" disabled={!edited||busy} onClick={()=>{load(snapshot);setIssue(null);setStatus("");}}>还原编辑</Button><Button type="submit" disabled={!edited||busy}><Save size={15}/>保存配置</Button></div>
  </form>;
}
