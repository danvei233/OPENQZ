import { useEffect, useState, type ComponentType, type ReactNode } from "react";
import { Check, ChevronRight, Clock3, Copy, Link2, LoaderCircle, Server, Trash2, Unlink } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Brand, ThemeSwitcher } from "./Shell";
import { clearReadCache, errText } from "./api";

type Confirmation = "unbind" | "forget" | "uninstall";
type Operation = Confirmation | "pair" | "resume";
type State = {
  hostId: number; origin: string; running: boolean; ready: boolean;
  busy: Operation | ""; code?: string; deadline?: number; failed?: Operation; error?: string;
};
type Submit = (action: Operation | "dismiss" | "cancel", body?: {origin: string}) => void;

function useService() {
  const [state, setState] = useState<State>();
  const [error, setError] = useState("");
  const [readError, setReadError] = useState("");
  const [pending, setPending] = useState(false);
  useEffect(() => {
    if (pending) return;
    const controller = new AbortController();
    let timer: number;
    async function poll() {
      let delay = 1500;
      try {
        const res = await fetch("/state", {cache:"no-store", signal:controller.signal});
        if (!res.ok) throw Error(await res.text());
        const next: State = await res.json();
        if (controller.signal.aborted) return;
        setReadError("");
        setState(next);
        if (next.busy) delay = 500;
      } catch (e) {
        if (!controller.signal.aborted) setReadError(errText(e));
      }
      if (!controller.signal.aborted) timer = window.setTimeout(poll, delay);
    }
    void poll();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [pending]);

  const submit: Submit = async (action, body) => {
    if (pending) return;
    setPending(true);
    setError("");
    try {
      const res = await fetch("/"+action, {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(body ?? {})});
      if (!res.ok) throw Error(await res.text());
    } catch (e) {
      setError(errText(e));
    } finally {
      setPending(false);
    }
  };
  return {state, error:readError || error, pending, submit};
}

function PairingCode({code, deadline, cancel}: {code:string; deadline:number; cancel:()=>void}) {
  const [feedback, setFeedback] = useState("");
  const left = Math.max(0, Math.ceil((deadline - Date.now())/1000));
  const time = [Math.floor(left/60), left%60].map(n=>String(n).padStart(2,"0")).join(":");
  useEffect(() => {
    if (!feedback) return;
    const timer = setTimeout(()=>setFeedback(""), 2200);
    return ()=>clearTimeout(timer);
  }, [feedback]);
  async function copy() {
    try {
      await navigator.clipboard.writeText(code);
    } catch {
      const field = document.createElement("textarea");
      field.value = code;
      document.body.append(field);
      field.select();
      const copied = document.execCommand("copy");
      field.remove();
      if (!copied) { setFeedback("请选中配对码，按 Ctrl+C 复制"); return; }
    }
    setFeedback("已复制");
  }
  return <>
    <div className="flex flex-col gap-3">
      <div className="flex items-center justify-between">
        <span className="font-medium">配对码</span>
        <span className="flex items-center gap-2 text-sm text-muted-foreground tabular-nums">
          <Clock3 size={14}/>{left ? `剩余 ${time}` : "配对码已过期"}
        </span>
      </div>
      <output id="code" className="select-all rounded-lg bg-muted py-4 text-center font-mono text-4xl font-semibold tracking-[.32em] indent-[.32em]">{code}</output>
    </div>
    <div className="flex items-center justify-between gap-3">
      <Button variant="ghost" onClick={cancel}>取消配对</Button>
      <Button disabled={!left} onClick={copy}>{feedback==="已复制" ? <Check/> : <Copy/>}{feedback || "复制配对码"}</Button>
    </div>
  </>;
}

function confirmation(action: Confirmation, origin: string) {
  switch (action) {
    case "unbind": return ["解除这台宿主机的绑定？", `将通知 ${origin} 撤销绑定并停止本机服务。虚拟机、配置和账本会保留。重新配对会建立独立账本。`, "确认解绑"];
    case "forget": return ["仅解除本机绑定？", "将停止服务并清除本机配对身份。原主控会保留节点记录，请稍后在主控手动解绑。", "清除本机身份"];
    case "uninstall": return ["卸载 OpenQZ Controller？", "Windows 将移除控制器服务、应用和快捷方式，保留虚拟机和 state 目录。如需同时撤销主控绑定，请先解绑。", "确认卸载"];
  }
}

function Setup({state, actions, error, pending, submit, onForget}: ReturnType<typeof useService> & {actions:ReactNode; onForget:()=>void}) {
  const [address, setAddress] = useState("");
  const [slow, setSlow] = useState(false);
  const waiting = !!state?.running && !state.ready;
  useEffect(() => {
    if (!waiting) { setSlow(false); return; }
    const timer = setTimeout(()=>setSlow(true), 30000);
    return ()=>clearTimeout(timer);
  }, [waiting]);

  const busy = state?.busy;
  const form = state && !state.hostId && !busy;
  const failedUnbind = state?.hostId && state.failed==="unbind";
  const stopped = state?.hostId && !state.running && !busy;
  let title = "正在打开本机控制台";
  let detail = "正在检查控制器服务状态…";
  if (form) {
    title = "连接主控";
    detail = "输入 OpenQZ 主控地址，获取这台宿主机的配对码。";
  } else if (busy==="pair") {
    title = state?.code ? "等待主控确认" : "正在生成配对码";
    detail = state?.code ? "在主控「节点 → 添加宿主机」中粘贴配对码，确认后将自动进入本机控制台。" : "正在检查 Hyper-V 服务并连接主控。";
  } else if (busy==="uninstall" || busy==="unbind" || busy==="forget") {
    title = busy==="uninstall" ? "正在启动卸载程序" : "正在解除绑定";
    detail = "请稍候…";
  } else if (failedUnbind) {
    title = "等待主控确认解绑";
    detail = "请在恢复连接后重试，或先清除本机身份，稍后再到原主控移除记录。";
  } else if (stopped) {
    title = "本机服务已停止";
    detail = "请检查 Hyper-V 和控制器服务状态，然后重新启动服务。";
  } else if (slow) {
    title = "仍在等待本机服务";
    detail = "请在事件查看器「Windows 日志 → 应用程序」中查看 openqz-host-controller 记录。";
  }
  return <div className="flex min-h-dvh flex-col">
    <header className="bar">
      <Brand/><ChevronRight size={14}/><strong>本地工作区</strong>
      <div className="bar-end"><div className="w-32"><ThemeSwitcher/></div>{actions}</div>
    </header>
    <div className="grid flex-1 place-items-center p-6">
      <div className="w-full max-w-lg">
        <header className="page-header"><div><h1>{title}</h1><p>{detail}</p></div></header>
        <section className="panel">
          <div className="panel-head">
            <h2 className="panel-title"><Server size={16}/>宿主机配对</h2>
            <Badge variant="secondary">Hyper-V</Badge>
          </div>
          <div className="flex flex-col gap-6 p-6">
            {(error || state?.error) && <div className="warning" role="alert">{error || state?.error}</div>}
            {form ? <form className="flex flex-col gap-6" onSubmit={e=>{
              e.preventDefault();
              const origin = String(new FormData(e.currentTarget).get("origin")).trim();
              setAddress(origin);
              submit("pair",{origin});
            }}>
              <div className="grid gap-2">
                <label htmlFor="address" className="font-medium">主控地址</label>
                <Input id="address" name="origin" required type="url" autoComplete="off" spellCheck={false} defaultValue={address} placeholder="https://panel.example.com"/>
              </div>
              <Button type="submit" disabled={pending}><Link2/>生成配对码</Button>
            </form> : busy==="pair" && state?.code && state.deadline ?
              <PairingCode code={state.code} deadline={state.deadline} cancel={()=>submit("cancel")}/> :
              failedUnbind ? <div className="flex justify-end gap-2">
                <Button variant="outline" onClick={()=>submit("dismiss")}>返回</Button>
                <Button variant="destructive" onClick={onForget}>仅解除本机绑定</Button>
              </div> : stopped ? <Button onClick={()=>submit("resume")} disabled={pending}>启动服务</Button> :
              <div className="flex items-center gap-3 text-muted-foreground"><LoaderCircle className="spin" size={16}/>{state?.origin || address || "正在连接…"}
                {busy==="pair" && <Button variant="ghost" className="ml-auto" onClick={()=>submit("cancel")}>取消配对</Button>}
              </div>}
          </div>
        </section>
      </div>
    </div>
  </div>;
}

export function Desktop({dashboard:Dashboard}: {dashboard:ComponentType<{localActions?:ReactNode}>}) {
  const service = useService();
  const {state, pending, submit, error} = service;
  const [dialog, setDialog] = useState<Confirmation>();
  const hostId = state?.hostId;
  useEffect(()=>{
    setDialog(undefined);
    if (hostId === 0) {
      clearReadCache();
      if (location.hash) history.replaceState(null,"",location.pathname);
    }
  }, [hostId]);
  const disabled = pending || !!state?.busy;
  const actions = <>
    {!!hostId && <Button id="unbind" variant="ghost" size="sm" title={state.origin} disabled={disabled} onClick={()=>setDialog("unbind")}><Unlink/>解绑</Button>}
    <Button variant="ghost" size="sm" disabled={disabled} onClick={()=>setDialog("uninstall")}><Trash2/>卸载服务</Button>
  </>;
  const confirm = dialog && confirmation(dialog, state?.origin || "");
  return <>
    {hostId && state.ready && !state.busy && !state.error && !error ?
      <Dashboard key={hostId} localActions={actions}/> :
      <Setup {...service} actions={actions} onForget={()=>setDialog("forget")}/>}
    {confirm && <Sheet open onOpenChange={open=>{if (!open) setDialog(undefined);}}>
      <SheetContent>
        <SheetHeader><SheetTitle>{confirm[0]}</SheetTitle><SheetDescription className="break-words">{confirm[1]}</SheetDescription></SheetHeader>
        <SheetFooter>
          <Button id="confirm" variant="destructive" disabled={disabled} onClick={()=>{setDialog(undefined);submit(dialog);}}>{confirm[2]}</Button>
          <Button variant="outline" onClick={()=>setDialog(undefined)}>取消</Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>}
  </>;
}
