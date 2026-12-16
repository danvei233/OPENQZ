import {createApp,defineComponent,h,ref,computed,onMounted,onBeforeUnmount} from 'vue';
import './argus.css';

const pages={processes:'进程',performance:'性能',services:'服务',startup:'启动',connections:'连接',history:'历史',hardware:'组件',settings:'设置',about:'关于'};
const columns={
  processes:[['name','名称'],['pid','PID'],['cpu','CPU 时间'],['memory','工作集'],['threads','线程'],['handles','句柄']],
  services:[['DisplayName','显示名称'],['Name','服务名称'],['State','状态'],['StartMode','启动类型'],['ProcessId','PID']],
  startup:[['Name','名称'],['Location','位置'],['User','用户']],
  connections:[['protocol','协议'],['LocalAddress','本地地址'],['LocalPort','本地端口'],['RemoteAddress','远端地址'],['RemotePort','远端端口'],['state','状态'],['OwningProcess','PID']],
  hardware:[['kind','类型'],['name','设备'],['detail','规格']]
};
const series=[['cpu','CPU','#0879b7'],['memory','内存','#835ac2'],['disk','磁盘','#b47916'],['net','网络','#248b66']];
const fmt=n=>n==null?'—':Number(n).toLocaleString('zh-CN',{maximumFractionDigits:1});
function size(n){if(n==null)return '—';let i=0;while(n>=1024&&i<4){n/=1024;i++;}return `${fmt(n)} ${['B','KiB','MiB','GiB','TiB'][i]}`;}
const clock=t=>new Date(t).toLocaleTimeString('zh-CN',{hour12:false});
const metric=(k,n)=>n==null?'—':k==='cpu'?fmt(n)+'%':size(n)+(k==='memory'?'':'/s');
function graph(data,key,color,large=false){
 const vals=data.map(d=>d[key]);const max=key==='cpu'?100:key==='memory'?data.at(-1)?.total:Math.max(1,...vals.filter(Number.isFinite));
 const width=large?720:160,height=large?200:44;
 const points=vals.map((v,i)=>v==null?'':`${i*width/Math.max(vals.length-1,1)},${height-2-(height-4)*Math.min(1,v/(max||1))}`).join(' ');
 return h('svg',{viewBox:`0 0 ${width} ${height}`,preserveAspectRatio:'none','aria-hidden':'true',class:large?'plot big':'plot'},[
 h('polyline',{points,fill:'none',stroke:color,'stroke-width':large?2.3:1.6,'vector-effect':'non-scaling-stroke'})]);
}
const taskComponent=api=>defineComponent({setup(){
 const page=ref('processes'),filter=ref(''),sort=ref('name'),descending=ref(false),rows=ref([]),selected=ref(null),samples=ref([]),chosen=ref('cpu'),interval=ref(5),auto=ref(true),showSide=ref(true),busy=ref(false),error=ref(''),sampleError=ref(''),stamp=ref(''),confirm=ref(false),changing=ref(false);
 let live=true,seq=0,timer,pendingPerf=false, perfEpoch=0;
 const machine=computed(()=>samples.value.at(-1)||{});
 const shown=computed(()=>{
 const q=filter.value.trim().toLocaleLowerCase(),key=sort.value;
 return rows.value.filter(x=>!q||Object.values(x).some(v=>String(v??'').toLocaleLowerCase().includes(q))).sort((a,b)=>{
 let x=a[key],y=b[key];return (typeof x==='number'&&typeof y==='number'?x-y:String(x??'').localeCompare(String(y??''),'zh-CN',{numeric:true}))*(descending.value?-1:1);});
 });
 const id=(r)=>page.value==='processes'?`${r.pid}/${r.start}`:JSON.stringify(r);
 const detail=computed(()=>rows.value.find(r=>id(r)===selected.value));
 async function read(view,force){
  let list=[],part=await api.call('taskData',{view,refresh:force});const at=part.at;
  for(;;){list.push(...(part.rows||[]));if(part.next>=part.total)break;if(!live||part.next!==list.length||!part.next)throw Error('读取分页中断');part=await api.call('taskData',{view,snapshot:part.snapshot,offset:part.next});}
  return {list,at};
 }
 async function sample(force=false){
  if(pendingPerf)return;pendingPerf=true;const epoch=perfEpoch;
  try{const {list,at}=await read('performance',force);if(!live||epoch!==perfEpoch||!list.length)return;sampleError.value='';if(samples.value.at(-1)?.at===at)return;
   const v=list[0];samples.value=[...samples.value.slice(-119),{...v,at,memory:v.total!=null&&v.free!=null?v.total-v.free:null}];
  }catch(e){if(live)sampleError.value=e.message;}finally{pendingPerf=false;}
 }
 async function load(force=false){
  const view=page.value,run=++seq;error.value='';busy.value=!!columns[view];
  if(['processes','performance','history'].includes(view))void sample(force);
  if(!columns[view])return;
  try{const {list,at}=await read(view,force);if(live&&run===seq){rows.value=list;stamp.value=at;if(!detail.value){selected.value=null;confirm.value=false;}}}
  catch(e){if(live&&run===seq)error.value=e.message;}finally{if(live&&run===seq)busy.value=false;}
 }
 function go(k){if(k===page.value)return;page.value=k;filter.value='';rows.value=[];selected.value=null;stamp.value='';confirm.value=false;sort.value=columns[k]?.[0][0]||'';descending.value=false;void load();}
 function tick(){if(live){if(!document.hidden&&auto.value&&!busy.value&&!changing.value&&!confirm.value)void load();timer=setTimeout(tick,interval.value*1000);}}
 const stop=()=>{live=false;clearTimeout(timer);++seq;};
 onMounted(()=>{void load();timer=setTimeout(tick,5000);window.addEventListener('pagehide',stop,{once:true});});onBeforeUnmount(stop);
 const button=(label,act,attr={})=>h('button',{type:'button',onClick:act,...attr},label);
 function value(k,v){return k==='memory'?size(v):k==='cpu'?`${fmt(v)} s`:v??'—';}
 const stats=()=>h('div',{class:'ag-stats'},series.map(([k,label,color])=>button([h('small',[h('i',{style:{background:color}}),label]),h('strong',metric(k,machine.value[k])),graph(samples.value,k,color)],()=>{chosen.value=k;go('performance');},{class:'ag-stat'})));
 const fields=pairs=>h('dl',pairs.flatMap(([k,v])=>[h('dt',k),h('dd',v??'—')]));
 async function terminate(){
  const r=detail.value;if(!r||changing.value)return;changing.value=true;
  try{await api.call('stopHostProcess',{processId:r.pid,startTime:r.start});confirm.value=false;selected.value=null;await load(true);}catch(e){error.value=e.message;}finally{changing.value=false;}
 }
 function inspector(){const r=detail.value,m=machine.value;
  return h('aside',[h('h2',r?r.name:'本机配置'),fields(r?columns.processes.map(([k,l])=>[l,value(k,r[k])]):[['宿主机',m.name],['处理器',m.model],['逻辑处理器',m.cores],['物理内存',size(m.total)],['系统启动',m.boot?new Date(m.boot).toLocaleString():'—']]),
   r&&r.pid>4&&r.start&&(confirm.value?h('div',[h('p',`结束 ${r.name}（PID ${r.pid}）？`),button('确认结束',terminate,{disabled:changing.value}),button('取消',()=>confirm.value=false)]):button('结束任务',()=>confirm.value=true))]);
 }
 function list(){const cols=columns[page.value];return h('div',{class:'ag-body'},[
 h('div',{class:'ag-list'},[h('div',{class:'ag-legend'},`${shown.value.length} ${pages[page.value]}${filter.value?' / '+rows.value.length:''}`),
 h('div',{class:'ag-scroll'},[h('table',[h('thead',[h('tr',cols.map(([k,l])=>h('th',{'aria-sort':sort.value===k?(descending.value?'descending':'ascending'):'none'},button(l+(sort.value===k?(descending.value?' ↓':' ↑'):''),()=>{descending.value=sort.value===k?!descending.value:false;sort.value=k;}))))]),h('tbody',shown.value.map(r=>h('tr',{class:id(r)===selected.value?'sel':'',onClick:()=>{selected.value=id(r);confirm.value=false;}},cols.map(([k])=>h('td',String(value(k,r[k])))))))]),!shown.value.length&&h('p',busy.value?'正在读取…':error.value?'':'暂无匹配记录')])]),page.value==='processes'&&showSide.value&&inspector()]);}
 function performance(){const [k,label,c]=series.find(s=>s[0]===chosen.value);return h('div',{class:'ag-perf'},[h('div',{class:'ag-devices'},series.map(([v,l,color])=>button([graph(samples.value,v,color),h('span',[h('b',l),h('small',metric(v,machine.value[v]))])],()=>chosen.value=v,{class:v===k?'active':''}))),h('section',[h('h2',label),h('p',k==='cpu'?machine.value.model:machine.value.name),graph(samples.value,k,c,true),fields([['当前',metric(k,machine.value[k])],['最后采样',machine.value.at?clock(machine.value.at):'—'],['样本',samples.value.length]])])]);}
 function body(){if(columns[page.value])return list();if(page.value==='performance')return performance();
 if(page.value==='history')return h('section',[h('h2','本次会话的采样历史'),h('div',{class:'ag-scroll'},h('table',[h('thead',h('tr',['时间',...series.map(x=>x[1])].map(x=>h('th',x)))),h('tbody',samples.value.slice().reverse().map(s=>h('tr',[h('td',clock(s.at)),...series.map(([k])=>h('td',metric(k,s[k])))])))]))]);
 if(page.value==='settings')return h('section',[h('h2','显示与采样'),h('label',[h('input',{type:'checkbox',checked:auto.value,onChange:e=>auto.value=e.target.checked}),' 自动刷新']),h('label',['采样间隔 ',h('select',{value:interval.value,onChange:e=>interval.value=Number(e.target.value)},[3,5,10,30].map(n=>h('option',{value:n},`${n} 秒`)))]),h('label',[h('input',{type:'checkbox',checked:showSide.value,onChange:e=>showSide.value=e.target.checked}),' 显示进程详情'])]);
 return h('section',[h('h2','Argus · Web 任务管理器'),fields([['界面参考','Ray-lea/Argus 0.8.0'],['渲染','Vue 3'],['数据来源','宿主机控制器 · Windows'],['宿主机',machine.value.name]])]);}
 return ()=>h('main',{class:'ag'},[h('header',[h('strong',[h('span',{class:'ag-mark','aria-hidden':'true'},'⠿'),'Argus']),columns[page.value]&&h('input',{type:'search',placeholder:'搜索名称、PID 或服务',value:filter.value,onInput:e=>filter.value=e.target.value}),button('刷新',()=>load(true),{disabled:busy.value})]),
 h('nav',Object.entries(pages).map(([k,label])=>button(label,()=>go(k),{'aria-current':page.value===k?'page':null}))),
 error.value&&h('p',{role:'alert'},error.value),['performance','processes','history'].includes(page.value)&&sampleError.value&&h('p',{role:'alert'},sampleError.value),page.value==='processes'&&stats(),body(),
 h('footer',[h('span',machine.value.name||'宿主机'),h('span',busy.value?'正在读取…':stamp.value?'更新于 '+clock(stamp.value):''),button(auto.value?`每 ${interval.value} 秒刷新`:'已暂停',()=>auto.value=!auto.value)])]);
}});
export function init(){}
export async function get(){return ()=>({mount(root,api){createApp(taskComponent(api)).mount(root);}});}
