export type EndpointDocs = {
  summary?: string; input?: unknown; output?: unknown;
  examples?: {name?: string; input?: unknown; output?: unknown}[];
};
export type ConfigField = {
  type:"section"|"divider"|"text"|"textarea"|"number"|"integer"|"select"|"switch"|"password";
  name?:string; label?:string; info?:string; show_info?:boolean; required?:boolean; pattern?:string;
  minimum?:number; maximum?:number; min_length?:number; max_length?:number;
  options?:{value:string;label:string}[];
};
export type PluginTab="overview"|"web"|"routes"|"functions"|"dependencies"|"config"|"pages"|"stop";
export type TopPage="plugins"|"logs"|"routes"|"functions"|"contracts"|"system-update";
export type WebPage={id?:string; title?:string; default?:boolean; calls?:string[]};
export type SidebarEntry={page:string;label?:string};
export type Destination={page:TopPage; pkg?:string; tab?:PluginTab; webPage?:string; contract?:string};
const pages:TopPage[]=["plugins","logs","routes","functions","contracts","system-update"];
const tabs:PluginTab[]=["overview","web","routes","functions","dependencies","config","pages","stop"];
export function currentPage():Destination {
  const [page,pkg,tab,webPage]=location.hash.slice(2).split("/");
  if(!location.hash.startsWith("#/")||!pages.includes(page as TopPage))return {page:"plugins"};
  if(page==="plugins"&&pkg&&/^(core|[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+)$/.test(pkg)){
    return {page,pkg,tab:tabs.includes(tab as PluginTab)?tab as PluginTab:"overview",
      webPage:tab==="web"&&/^[a-z][a-z0-9-]{0,39}$/.test(webPage??"")?webPage:undefined};
  }
  if(page==="contracts"&&pkg&&/^[A-Za-z][A-Za-z0-9_.-]{0,95}$/.test(pkg))return {page,contract:pkg};
  return {page:page as TopPage};
}
export function pageURL(d:Destination){
  if(d.page==="contracts"&&d.contract)return "#/contracts/"+encodeURIComponent(d.contract);
  return "#/"+d.page+(d.pkg?"/"+encodeURIComponent(d.pkg)+"/"+(d.tab??"overview"):"")+
    (d.tab==="web"&&d.webPage?"/"+encodeURIComponent(d.webPage):"");
}
