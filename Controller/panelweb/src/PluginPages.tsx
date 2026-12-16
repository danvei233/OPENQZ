import { ArrowUpRight, LayoutTemplate, PanelLeft } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { pluginPages, type Plugin } from "./api";

export function PluginPages({plugin,open}:{plugin:Plugin;open:(id?:string)=>void}){
  const pages=pluginPages(plugin);
  return <>
    <h2>插件页面</h2>
    <p className="page-directory-lead muted">查看此插件注册的所有页面，包括侧栏之外的页面。</p>
    {!pages.length?<div className="empty"><LayoutTemplate size={20}/><span>此插件尚未注册页面。</span></div>:
      <ul className="page-directory">
        {pages.map(page=>{
          const entry=plugin.sidebar?.find(entry=>entry.page===page.id);
          const title=page.title||"插件首页";
          return <li key={page.id??"legacy"}>
            <span className="page-directory-icon"><LayoutTemplate size={18}/></span>
            <div className="page-directory-detail">
              <div><strong>{title}</strong>{page.default&&<Badge variant="secondary">默认首页</Badge>}{entry&&<Badge variant="outline"><PanelLeft size={12}/>侧栏入口</Badge>}</div>
              <code>{page.id??"home"}</code>
            </div>
            <Button variant="outline" size="sm" aria-label={"打开 "+title} onClick={()=>open(page.id)}>打开页面<ArrowUpRight size={15}/></Button>
          </li>;
        })}
      </ul>}
  </>;
}
