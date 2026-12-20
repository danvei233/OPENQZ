import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { LoaderCircle } from "lucide-react";
import { api, panelBase, errText, pluginPages, pluginPath, type Plugin } from "./api";
import type { WebPage } from "./model";

const protocol="openice-ui-v1";
const maxInput=65536;
type AssetCredential = {key:string;pveKey?:string};
let assetCredential: Promise<AssetCredential> | undefined;
function getAssetCredential(){
  if(!assetCredential) {
    assetCredential=fetch(`${panelBase}/asset-key`,{credentials:"same-origin",cache:"no-store"})
      .then(async response=>{if(!response.ok)throw Error(`HTTP ${response.status}`);return response.json();})
      .catch(error=>{assetCredential=undefined;throw error;});
  }
  return assetCredential;
}

export function FederatedPage({plugin,page,navigate}:{plugin:Plugin;page:WebPage;navigate:(id:string)=>void}){
  const iframe=useRef<HTMLIFrameElement>(null);
  const [nonce]=useState(()=>crypto.randomUUID()),[state,setState]=useState<"loading"|"mounted"|"error">("loading");
  const [credential,setCredential]=useState<AssetCredential>();
  const target=useRef({plugin,navigate});
  useLayoutEffect(()=>{target.current={plugin,navigate};},[plugin,navigate]);
  const rev=plugin.web_revision;
  const routerPage=["com.openqz.hyperv.port-mapping","com.openqz.pve.port-mapping"].includes(plugin.package)&&page.id==="router";
  const pvePage=plugin.package==="com.openqz.pve.web-proxy"&&page.id==="manage";
  const integration=pvePage?"pve":routerPage?"ikuai":"";
  const assetKey=pvePage?credential?.pveKey:credential?.key;
  const dir=page.id?"_openice-pages/"+encodeURIComponent(page.id)+"/":"";
  const url=integration&&assetKey?`${panelBase}/assets/${assetKey}/integrations/${integration}/`:rev&&assetKey?`${panelBase}/assets/${assetKey}/plugin-ui/${encodeURIComponent(plugin.package)}/${rev}/${dir}_openice.html#${nonce}`:undefined;
  useEffect(()=>{
    let live=true;
    getAssetCredential()
      .then(value=>{if(live)setCredential(value);})
      .catch(()=>{if(live)setState("error");});
    return ()=>{live=false;};
  },[]);
  useEffect(()=>{
    if(!rev||integration)return;
    let alive=true, inFlight=0, highest=0, leaving=false;
    const pending:Array<()=>void>=[];
    const drain=()=>{while(alive&&inFlight<4&&pending.length){inFlight++;pending.shift()!();}};
    const timer=window.setTimeout(()=>setState("error"),12000);
    const post=(data:object)=>iframe.current?.contentWindow?.postMessage({protocol,nonce,...data},"*");
    const sendTheme=()=>post({type:"theme",theme:document.documentElement.dataset.theme});
    const themeObserver=new MutationObserver(sendTheme);
    themeObserver.observe(document.documentElement,{attributes:true,attributeFilter:["data-theme"]});
    function message(e:MessageEvent){
      const d=e.data;
      if(e.source!==iframe.current?.contentWindow||e.origin!=="null"||d?.protocol!==protocol||d.nonce!==nonce)return;
      if(d.type==="ready"){sendTheme();return;}
      if(d.type==="mounted"){clearTimeout(timer);setState("mounted");return;}
      if(d.type==="navigate"&&typeof d.page==="string"){
        const nav=target.current;
        if(!leaving&&d.page!==page.id&&pluginPages(nav.plugin).some(p=>p.id===d.page)){leaving=true;nav.navigate(d.page);}
        return;
      }
      if(d.type!=="call"||!Number.isSafeInteger(d.id)||d.id<=highest)return;
      highest=d.id;
      const reply=(data:object)=>{if(alive)post({type:"result",id:d.id,...data});};
      if(typeof d.function!=="string"||!page.calls?.includes(d.function)) {reply({error:"此功能未开放给插件页面"});return;}
      try{
        const serialized=JSON.stringify(d.input??null);
        if(new TextEncoder().encode(serialized).length>maxInput||pending.length>=64)throw Error("请求超出限制");
      }catch(e){reply({error:errText(e)});return;}
      pending.push(()=>{void api(pluginPath(plugin,"web-call"),"POST",{revision:rev,page:page.id,function:d.function,input:d.input??null})
        .then(result=>reply({result})).catch(e=>reply({error:errText(e)})).finally(()=>{inFlight--;drain();});});
      drain();
    }
    window.addEventListener("message",message);
    return ()=>{alive=false;clearTimeout(timer);themeObserver.disconnect();window.removeEventListener("message",message);};
  },[nonce,plugin.package,rev,page.id,integration,JSON.stringify(page.calls??[])]);
  if(!rev)return <div className="empty">启用插件后可打开此页面。</div>;
  if(pvePage&&credential&&!assetKey)return <p className="warning" role="alert">请更新主控后再打开 PVE Web 管理。</p>;
  return <div className="plugin-screen" data-mounted={state!=="loading"}>
    {state==="loading"&&<div className="plugin-screen-loading" role="status"><LoaderCircle size={17} className="spin"/>正在加载 {page.title||"插件页面"}…</div>}
    {state==="error"&&<p className="warning" role="alert">插件页面未完成加载。请查看插件日志或重新进入页面。</p>}
    {url&&<iframe className="plugin-frame" inert={state==="loading"} ref={iframe} src={url} title={page.title||"插件页面"} onLoad={()=>{if(integration)setState("mounted");}} sandbox={integration?"allow-scripts allow-forms allow-downloads":"allow-scripts"} referrerPolicy="no-referrer"/>}
  </div>;
}
