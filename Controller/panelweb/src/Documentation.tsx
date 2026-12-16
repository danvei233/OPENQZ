import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { useId, useState, type ReactNode } from "react";
import { ChevronDown } from "lucide-react";
import type { EndpointDocs } from "./model";

export function RichText({text}:{text:string}){
  return <div className="rich-text"><Markdown remarkPlugins={[remarkGfm]} skipHtml components={{
    img:({alt})=>alt?<span>{alt}</span>:null,
    a:({href,children})=>href&&/^https?:\/\//i.test(href)?<a href={href} target="_blank" rel="noopener noreferrer">{children}</a>:<span>{children}</span>,
  }}>{text}</Markdown></div>;
}
function Model({label,value}:{label:string;value:unknown}){
  if(!hasModel(value))return null;
  return <div className="model-block">{label&&<h4>{label}</h4>}<pre>{typeof value==="string"?value:JSON.stringify(value,null,2)}</pre></div>;
}
const hasModel=(value:unknown)=>value!==undefined&&value!=="";
function Disclosure({label,children}:{label:string;children:ReactNode}){
  const id=useId(),[open,setOpen]=useState(false);
  return <div className="endpoint-disclosure" data-open={open}>
    <button type="button" aria-controls={id} aria-expanded={open} onClick={()=>setOpen(!open)}>
      <ChevronDown size={15} aria-hidden="true"/><span>{label}</span>
    </button>
    <div className="disclosure-content" id={id} aria-hidden={!open} inert={!open}>
      <div className="disclosure-clip"><div className="disclosure-inner">{children}</div></div>
    </div>
  </div>;
}
export function EndpointReference({docs,input,output}:{docs?:EndpointDocs;input?:unknown;output?:unknown}){
  const inValue=docs?.input??input, outValue=docs?.output??output;
  const examples=docs?.examples??[];
  if(!docs?.summary&&!hasModel(inValue)&&!hasModel(outValue)&&!examples.length)return <p className="muted">此项尚无文档。</p>;
  return <div className="endpoint-ref">
    {docs?.summary&&<RichText text={docs.summary}/>}
    {hasModel(inValue)&&<Disclosure label="输入模型"><Model label="" value={inValue}/></Disclosure>}
    {hasModel(outValue)&&<Disclosure label="输出模型"><Model label="" value={outValue}/></Disclosure>}
    {!!examples.length&&<Disclosure label="示例">{examples.map((ex,i)=><div key={i} className="example"><strong>{ex.name||`示例 ${i+1}`}</strong><div className="model-grid"><Model label="输入" value={ex.input}/><Model label="输出" value={ex.output}/></div></div>)}</Disclosure>}
  </div>;
}
