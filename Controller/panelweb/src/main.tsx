import { useEffect, useRef, useState, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { CircleAlert, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { api, desktop, errText, pluginPages, readLogStream, startSession, type Host, type Log, type Plugin } from "./api";
import { Desktop } from "./Desktop";
import { Shell, type Page, type PageShortcut } from "./Shell";
import { Overview } from "./Overview";
import { Catalog } from "./Catalog";
import { Contracts } from "./Contracts";
import { Logs } from "./Logs";
import { Inventory } from "./Inventory";
import { currentPage,pageURL,type Destination,type PluginTab } from "./model";
import { Inspector } from "./Inspector";
import { FederatedPage } from "./FederatedPage";
import { SystemUpdate } from "./SystemUpdate";
import { useSystemUpdate } from "./useSystemUpdate";
import "./style.css";
import "./plugin.css";
import "./motion.css";
const tail=<T,>(items:T[])=>items.slice(-600);
function pageShortcuts(plugins:Plugin[]):PageShortcut[]{
  return plugins.flatMap(plugin=>(plugin.sidebar??[]).flatMap(entry=>{
    const page=pluginPages(plugin).find(page=>page.id===entry.page);
    return page?[{plugin,page,label:entry.label||page.title||entry.page}]:[];
  }));
}
function Dashboard({localActions}:{localActions?:ReactNode}) {
  const [plugins,setPlugins]=useState<Plugin[]>([]), [host,setHost]=useState<Host | null>(null), [logs,setLogs]=useState<Log[]>([]);
  const [connection,setConnection]=useState("连接中"), [destination,navigate]=useState(currentPage);
  const currentRoute=useRef(pageURL(destination));
  const activeTransition=useRef<ViewTransition | null>(null);
  const [error,setError]=useState(""), [attempt,setAttempt]=useState(0), [refreshing,setRefreshing]=useState(false);
  const refresh=async()=>{setPlugins((await api<Plugin[]>("plugins")) ?? []);};
  useEffect(()=>{
    let live=true, retry:ReturnType<typeof setTimeout> | undefined, timer:ReturnType<typeof setInterval> | undefined;
    const controller=new AbortController();
    async function connect() {
      try {await readLogStream(controller.signal,()=>{if(live)setConnection("在线");},l=>{if(live)setLogs(prev=>tail([...prev,l]));});}
      catch { /* Transient connections are retried below. */ }
      if(live){setConnection("重连中");retry=setTimeout(()=>void connect(),2000);}
    }
    (async()=>{
      setError("");setConnection("连接中"); await startSession();
      const [h,list,initial]=await Promise.all([api<Host>("status"),api<Plugin[]>("plugins"),api<Log[]>("logs")]);if(!live)return;
      setHost(h);setPlugins(list??[]);setLogs(tail(initial??[]));
      void connect();
      timer=setInterval(()=>{if(document.hidden)return;api<Plugin[]>("plugins").then(p=>{if(live)setPlugins(p??[]);}).catch(()=>{});},10000);
    })().catch(e=>{if(live){setConnection("离线");setError(errText(e));setHost(null);}});
    return()=>{live=false;controller.abort();clearTimeout(retry);clearInterval(timer);};
  },[attempt]);
  useEffect(()=>{
    const change=()=>move(currentPage());
    window.addEventListener("popstate",change);window.addEventListener("hashchange",change);
    return ()=>{window.removeEventListener("popstate",change);window.removeEventListener("hashchange",change);};
  },[]);
  function move(next:Destination){
    const url=pageURL(next);
    if(currentRoute.current===url)return;
    currentRoute.current=url;
    const apply=()=>{navigate(next);window.scrollTo({top:0,behavior:"instant"});};
    if(activeTransition.current){
      activeTransition.current.skipTransition();
      activeTransition.current=null;
      apply();
      return;
    }
    if(document.startViewTransition&&!matchMedia("(prefers-reduced-motion: reduce)").matches){
      const transition=document.startViewTransition(()=>{if(currentRoute.current===url)flushSync(apply);});
      activeTransition.current=transition;
      // Resizes and fast navigation may skip the animation; the route still applies.
      void transition.ready.catch(()=>{});
      void transition.finished.finally(()=>{if(activeTransition.current===transition)activeTransition.current=null;});
    }else apply();
  }
  function show(next:Destination){
    const url=pageURL(next);if(location.hash!==url)history.pushState(null,"",url);
    move(next);
  }
  const {page,pkg,tab,webPage,contract}=destination;
  const updates=useSystemUpdate(!!host, page==="system-update");
  const updateLabel=updates.running ? (updates.status?.task?.action==="rollback"?"回滚中":"更新中")
    : updates.status?.available ? updates.status.latest?.tag : undefined;
  const active=plugins.find(p=>p.package===pkg);
  const isPluginScreen=tab==="web";
  const declared=active?pluginPages(active):[];
  const shownPage=isPluginScreen?(webPage?declared.find(p=>p.id===webPage):declared.find(p=>p.default)??declared[0]):undefined;
  const [revision,setRevision]=useState(0);
  const go=(page:Page)=>show({page});
  const openContract=(contract?:string)=>show({page:"contracts",contract});
  function open(pkg:string,tab?:PluginTab,webPage?:string){
    const p=tab===undefined?plugins.find(p=>p.package===pkg):undefined;
    const defaultPage=p?.web_revision?pluginPages(p).find(page=>page.default):undefined;
    show({page:"plugins",pkg,tab:tab??(defaultPage?"web":"overview"),webPage:webPage??defaultPage?.id});
  }
  async function reload(){setRefreshing(true);try{if(page==="plugins")await api("rescan","POST",{});await refresh();setRevision(n=>n+1);setError("");}catch(e){setError(errText(e));}finally{setRefreshing(false);}}
  return <Shell page={page} go={go} host={host} connection={connection} localActions={localActions} updateLabel={updateLabel} counts={{plugins:plugins.length}} activePlugin={active} activeWebPage={shownPage?.id}
    pluginScreen={isPluginScreen?(shownPage?.title||"插件页面"):undefined} managePlugin={isPluginScreen&&active&&declared.some(page=>page.id==="settings")?()=>open(active.package,"web","settings"):undefined}
    shortcuts={pageShortcuts(plugins)} openShortcut={({plugin,page})=>open(plugin.package,"web",page.id)}
    action={page==="system-update" ?
      <Button variant="outline" disabled={!host||!!updates.pending} onClick={()=>void updates.refresh()}><RefreshCw className={updates.pending==="read"?"spin":""}/>刷新</Button> :
      <Button size="default" variant={page==="plugins"?"default":"outline"} disabled={!host||refreshing} onClick={()=>void reload()}><RefreshCw size={14} className={refreshing?"spin":""}/>{page==="plugins"?"扫描插件":"刷新"}</Button>}>
    {error&&<div className="banner" role="alert"><CircleAlert size={17}/><span>{error}</span><button onClick={()=>setAttempt(n=>n+1)}>重新连接</button></div>}
    {page==="system-update"&&host&&<SystemUpdate updates={updates}/>}
    {page==="logs"&&<div className="dashboard motion-panel"><Logs logs={logs} connection={connection}/><Overview host={host} plugins={plugins} open={open} showPlugins={()=>go("plugins")}/></div>}
    <div className="motion-panel" hidden={page!=="plugins"||!!pkg}><Inventory plugins={plugins} loaded={!!host} refresh={refresh} open={open}/></div>
    {page==="plugins"&&pkg&&(active?(isPluginScreen?
      shownPage?<FederatedPage key={pkg+":"+shownPage.id+":"+active.web_revision} plugin={active} page={shownPage} navigate={id=>open(pkg,"web",id)}/>:<div className="empty">此插件页面已移除或尚未注册。</div>
      :<Inspector key={active.package} p={active} tab={tab??"overview"} select={(tab,id)=>open(active.package,tab,id)} open={open} openContract={openContract} back={()=>go("plugins")} catalog={plugins} refresh={refresh}/>):<div className="empty">{host?"未找到该插件。":"正在读取插件…"}</div>)}
    {(page==="routes"||page==="functions")&&host&&<div className="motion-panel"><Catalog key={page} kind={page} open={pkg=>open(pkg,page)} revision={revision}/></div>}
    {page==="contracts"&&host&&<Contracts selected={contract} select={openContract} openPlugin={open} plugins={plugins} refreshPlugins={refresh} revision={revision}/>}
  </Shell>;
}
createRoot(document.getElementById("root")!).render(desktop ? <Desktop dashboard={Dashboard}/> : <Dashboard/>);
