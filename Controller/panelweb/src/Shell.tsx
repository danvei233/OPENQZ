import { panelBase } from "./api";
import { useLayoutEffect, useState, type ReactNode } from "react";
import { Activity, Box, ChevronRight, Code2, Cpu, FileCheck2, Monitor, Moon, Network, Sun, X, PanelsTopLeft, Settings2, Download } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { Sidebar, SidebarProvider, SidebarMenu, SidebarMenuItem, SidebarMenuButton, SidebarTrigger, useSidebar } from "@/components/ui/sidebar";

import type { TopPage, WebPage } from "./model";
import { running, stateLabel, type Plugin, type Host } from "./api";

export const pages = {

  plugins: { label: "插件管理", sub: "查看已安装的插件，管理启用状态、接口和配置。", Icon: Box },
  logs: { label: "运行日志", sub: "查看内核和插件的实时事件。", Icon: Activity },
  routes: { label: "HTTP 路由", sub: "浏览已声明的接口及当前可访问的路径。", Icon: Network },
  functions: { label: "函数目录", sub: "查看插件导出的函数、签名及可用状态。", Icon: Code2 },
  contracts: { label: "契约管理", sub: "定义标准接口、查看实现插件，并管理契约的当前提供者。", Icon: FileCheck2 },
  "system-update": { label: "系统更新", sub: "管理本机控制器版本和更新设置。", Icon: Download },
};
export type Page = TopPage;
type Theme = "dark" | "light" | "system";
const themes = [["dark","暗色",Moon],["light","浅色",Sun],["system","跟随系统",Monitor]] as const;
const themeKey = "openice.appearance";
function preference(): Theme {
  const saved=localStorage.getItem(themeKey);
  return saved==="system" || saved==="light" ? saved : "dark";
}
function useAppearance(){
  const [theme,setTheme]=useState<Theme>(preference);
  useLayoutEffect(()=>{
    const mq=matchMedia("(prefers-color-scheme: dark)");
    const update=()=>{const v=theme==="system"?(mq.matches?"dark":"light"):theme;document.documentElement.classList.toggle("dark",v==="dark");document.documentElement.dataset.theme=v;document.documentElement.style.colorScheme=v;};
    update(); mq.addEventListener("change",update);
    return ()=>mq.removeEventListener("change",update);
  },[theme]);
  return {theme,choose:(value:Theme)=>{localStorage.setItem(themeKey,value);setTheme(value);}};
}
export function ThemeSwitcher(){
  const {theme,choose}=useAppearance();
  return <ToggleGroup className="theme-group" type="single" value={theme} onValueChange={v=>{if(v==="dark"||v==="light"||v==="system"){choose(v);}}} aria-label="界面主题">
      {themes.map(([value,label,Icon])=><ToggleGroupItem key={value} value={value} aria-label={label}><span title={label}><Icon size={16}/></span></ToggleGroupItem>)}
    </ToggleGroup>;
}
export function Brand({children}:{children?:ReactNode}){
  return <div className="brand"><img src="./ice.svg" alt=""/><strong>OpenIce</strong>{children}</div>;
}
export function Chip({p}:{p:Plugin}){
  return <Badge variant={p.error?"destructive":"secondary"} className={running(p)?"good-badge":""}><i className="dot"/>{stateLabel(p)}</Badge>;
}
export function PluginIcon({plugin}:{plugin:Plugin}){
  const [failed,setFailed]=useState("");
  const key=plugin.logo_digest;
  return <span className="item-icon">{key&&failed!==key?<img alt="" src={panelBase+"/plugin-media/"+encodeURIComponent(plugin.package)+"/"+key} onError={()=>setFailed(key)}/>:plugin.package==="core"?<Cpu size={18}/>:<Box size={18}/>}</span>;
}
export type PageShortcut={plugin:Plugin;page:WebPage;label:string};
function ShellLayout({page,go,counts,host,connection,action,children,activePlugin,activeWebPage,pluginScreen,managePlugin,shortcuts,openShortcut,localActions,updateLabel}:{
  localActions?:ReactNode;
  updateLabel?:string;
  page:Page;go:(p:Page)=>void;counts:Partial<Record<Page,number>>;host:Host|null;connection:string;action?:ReactNode;children:ReactNode;
  activePlugin?:Plugin;activeWebPage?:string;pluginScreen?:string;managePlugin?:()=>void;shortcuts:PageShortcut[];openShortcut:(entry:PageShortcut)=>void
}){
  const {setOpenMobile, isMobile, open}=useSidebar();
  const nav=(p:Page)=>{go(p);setOpenMobile(false);};
  return <><Sidebar><div className="rail">
      <Brand><button className="mobile" aria-label="关闭侧边栏" onClick={()=>setOpenMobile(false)}><X size={18}/></button></Brand>
      <div className="workspace-card"><div className="ws-icon"><PanelsTopLeft size={18}/></div><div><strong>本地工作区</strong><small>Local workspace</small></div></div>
      <nav aria-label="主导航">
      {!!shortcuts.length&&<><div className="rail-label">插件页面</div><SidebarMenu aria-label="插件页面入口">{shortcuts.map(entry=>{
        const {plugin,page,label}=entry, current=plugin.package===activePlugin?.package&&page.id===activeWebPage;
        return <SidebarMenuItem key={plugin.package+"/"+page.id}><SidebarMenuButton aria-current={current?"page":undefined} isActive={current} title={(plugin.name||plugin.package)+" · "+label} onClick={()=>{openShortcut(entry);setOpenMobile(false);}}><PluginIcon plugin={plugin}/><span>{label}</span></SidebarMenuButton></SidebarMenuItem>;
      })}</SidebarMenu></>}
      <SidebarMenu className="mt-3"><SidebarMenuItem>
        <SidebarMenuButton isActive={page==="system-update"} aria-current={page==="system-update"?"page":undefined} onClick={()=>nav("system-update")}>
          <Download size={18}/><span className="shrink-0">系统更新</span>{updateLabel&&<small title={updateLabel} className="truncate text-(--good)">{updateLabel}</small>}
        </SidebarMenuButton>
      </SidebarMenuItem></SidebarMenu>
      <details className="kernel-navigation"><summary>工作区与能力目录</summary><SidebarMenu>{(Object.keys(pages) as Page[]).filter(p=>p!=="system-update").map((p,i)=>{const {Icon,label}=pages[p]; return <SidebarMenuItem key={p}>
        {(i===0||i===2)&&<div className="rail-label">{i===0?"工作区":"能力目录"}</div>}
        <SidebarMenuButton isActive={p===page&&!activePlugin} aria-current={p===page&&!activePlugin?"page":undefined} onClick={()=>nav(p)}><Icon size={18}/><span>{label}</span>{counts[p]!==undefined&&<small>{counts[p]}</small>}</SidebarMenuButton></SidebarMenuItem>;})}</SidebarMenu>
</details>
      </nav>
      <div className="rail-bottom"><div className="appearance"><div className="rail-label">界面外观</div><ThemeSwitcher/></div><div className="rail-host"><div className="host-icon"><Activity size={16}/></div><div><b>OpenIce 内核</b><small>{host?.platform??"正在连接"}</small></div><i className={"signal "+(host?"ok":"")}/></div></div>
    </div></Sidebar>
    <div className="canvas"><header className="bar"><SidebarTrigger aria-label="切换侧边栏" className="rail-trigger"/><PanelsTopLeft className="crumb-icon" size={15}/><span>工作区</span><ChevronRight size={14}/><strong className="workspace-crumb">{pages[page].label}</strong>{activePlugin&&<><ChevronRight className="plugin-crumb" size={14}/><span className="plugin-crumb">{activePlugin.name||activePlugin.package}</span></>}
      {pluginScreen&&<><ChevronRight className="plugin-crumb" size={14}/><strong className="screen-crumb">{pluginScreen}</strong></>}
      {updateLabel&&page!=="system-update"&&(isMobile||!open)&&
        <Button size="icon-sm" variant="ghost" className="relative shrink-0" title={"系统更新："+updateLabel} aria-label={"系统更新："+updateLabel} onClick={()=>go("system-update")}>
          <Download/><i className="signal ok absolute right-0 top-0"/>
        </Button>}
      <div className="bar-end">{managePlugin&&<Button variant="ghost" size="sm" className="screen-settings" aria-label="插件设置" onClick={managePlugin}><Settings2 size={15}/><span>插件设置</span></Button>}<span className="connection"><i className={"signal "+(connection==="在线"?"ok":"")}/>{connection==="在线"?"已连接":connection}</span>{host?.debug&&<Badge variant="outline" className="notice-badge">调试模式</Badge>}{localActions}</div></header>
      <main className={pluginScreen?"plugin-screen-main":undefined}>{!activePlugin&&!pluginScreen&&<header className="page-header"><div><h1>{pages[page].label}</h1><p>{pages[page].sub}</p></div>{action}</header>}{children}</main>
    </div>
  </>;
}
export function Shell(props: Parameters<typeof ShellLayout>[0]){return <SidebarProvider className="app-shell"><ShellLayout {...props}/></SidebarProvider>;}
