import {useState,useEffect,useRef} from "react";
import {Activity,ArrowDownToLine,Hash,ListFilter,Pause,Play,Radio} from "lucide-react";
import type {Log} from "./api";
function clock(value:string) { const d = new Date(value); return Number.isNaN(+d) ? value : d.toLocaleTimeString("zh-CN",{hour12:false}); }
export function Logs({logs,connection}:{logs:Log[];connection:string}) {
  const [level,setLevel]=useState("全部级别"), [frozen,setFrozen]=useState<Log[] | null>(null);
  const stream=useRef<HTMLDivElement>(null), follow=useRef(true);
  const entries=(frozen ?? logs).filter(l=>level==="全部级别" || (l.level?.toUpperCase().replace("WARNING","WARN")===level));
  useEffect(()=>{if(stream.current && follow.current) stream.current.scrollTop=stream.current.scrollHeight;},[logs,level,frozen]);
  return <section className="panel console">
    <div className="panel-head"><span className="panel-title"><Activity size={16}/>事件流</span><span className={"live "+(connection==="在线" && !frozen?"online":"")}><i/>{frozen?"已暂停":connection==="在线"?"实时":"日志流"}</span></div>
    <div className="log-tools"><span><Activity size={14}/>内核与插件</span><div><label className="level"><ListFilter size={13}/><select aria-label="日志级别" value={level} onChange={e=>setLevel(e.target.value)}>{["全部级别","DEBUG","INFO","WARN","ERROR"].map(l=><option key={l}>{l}</option>)}</select></label><button className="tool" aria-label={frozen?"恢复日志滚动":"暂停日志滚动"} title={frozen?"恢复日志滚动":"暂停日志滚动"} onClick={()=>setFrozen(frozen?null:[...logs])}>{frozen?<Play size={15}/>:<Pause size={15}/>}</button></div></div>
    <div className="stream" ref={stream} onScroll={e=>{const s=e.currentTarget; follow.current=s.scrollHeight-s.clientHeight-s.scrollTop<30;}} tabIndex={0} aria-label="事件日志">
      {entries.map((l,i)=><div className="line" key={i}><time title={l.time}>{clock(l.time)}</time><b className={"severity "+(l.level || "info").toLowerCase()}>{(l.level||"INFO").toUpperCase()}</b><div><span className="source">{l.package || "host"}</span><span className="message">{l.message}</span></div></div>)}
      {!entries.length && <div className="idle"><Radio size={25}/><strong>{level==="全部级别"?"等待运行事件":"暂无此级别的日志"}</strong><span>{level==="全部级别"?"服务和插件产生的日志会显示在这里。":"可切换级别查看其他事件。"}</span></div>}
    </div>
    <div className="stream-footer"><span><Hash size={12}/>{entries.length} 条记录</span><button onClick={()=>{follow.current=true;stream.current?.scrollTo({top:stream.current.scrollHeight});}}><ArrowDownToLine size={12}/>跳至最新</button></div>
  </section>;
}
