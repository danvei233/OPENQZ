import { useState } from "react";
import { Download, FileText, Globe, History, LoaderCircle, Search, Settings2, ShieldCheck, Undo2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { RichText } from "./Documentation";
import { errText } from "./api";
import { UpdateSheet, type UpdateDialog } from "./UpdateSheet";
import type { UpdateTask, useSystemUpdate } from "./useSystemUpdate";

const phases: Record<string,string> = {
  downloading:"正在下载", verifying:"正在校验更新包", staging:"正在准备文件", restarting:"控制器正在重启",
  health:"正在检查服务健康状态", success:"已完成", failed:"失败", reverted:"已自动回退",
};
const sources: Record<string,string> = {auto:"自动（CNB 优先）", cnb:"CNB", github:"GitHub", local:"本地备份"};
const sourceName = (name: string) => sources[name] || name || "-";
const time = (stamp?: string) => stamp ? new Date(stamp).toLocaleString("zh-CN", {hour12:false}) : "-";
const operation = (task: UpdateTask) => task.action==="rollback" ? "回滚" : "更新";
function size(bytes?: number) {
  if (!bytes) return "-";
  const unit = Math.min(3, Math.floor(Math.log2(bytes)/10));
  return Number((bytes/1024**unit).toFixed(2))+" "+["B","KiB","MiB","GiB"][unit];
}

function TaskProgress({task, running}: {task: UpdateTask; running: boolean}) {
  return <section className="panel grid gap-3 p-4" role="status">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h2 className="panel-title">{running && <LoaderCircle size={16} className="spin"/>}
        {operation(task)} {task.version}
        {task.source && <span className="muted font-normal">{sourceName(task.source)}</span>}
      </h2>
      <span className={task.phase==="success" ? "text-(--good)" : running ? "tabular-nums" : "text-(--warn)"}>
        {phases[task.phase] || task.phase}{running && " "+task.progress+"%"}
      </span>
    </div>
    {running && <progress className="h-2 w-full accent-primary" aria-label="任务进度" value={task.progress} max={100}/>}
    {task.error && <p className="text-(--warn)">{task.error}</p>}
  </section>;
}

function UpdateHistory({entries}: {entries: UpdateTask[]}) {
  return <section className="panel directory">
    <div className="panel-head"><h2 className="panel-title"><History size={16}/>更新历史</h2></div>
    {entries?.length ? <Table aria-label="更新历史">
      <TableHeader><TableRow>
        {["操作","目标版本","来源","操作人","开始时间","完成时间","结果"].map(label=><TableHead key={label}>{label}</TableHead>)}
      </TableRow></TableHeader>
      <TableBody>{entries.map(entry=><TableRow key={entry.started_at}>
        <TableCell>{operation(entry)}</TableCell><TableCell>{entry.version}</TableCell>
        <TableCell>{sourceName(entry.source)}</TableCell><TableCell>{entry.actor || "-"}</TableCell>
        <TableCell>{time(entry.started_at)}</TableCell><TableCell>{time(entry.finished_at)}</TableCell>
        <TableCell>{phases[entry.phase] || entry.phase}
          {entry.error && <p className="min-w-36 whitespace-normal text-(--warn)">{entry.error}</p>}
        </TableCell>
      </TableRow>)}</TableBody>
    </Table> : <p className="muted p-4">暂无更新记录</p>}
  </section>;
}

export function SystemUpdate({updates}: {updates: ReturnType<typeof useSystemUpdate>}) {
  const {status, checking, running, busy, error, request} = updates;
  const [dialog, setDialog] = useState<UpdateDialog>();
  const [failure, setFailure] = useState("");
  const [notice, setNotice] = useState("");
  if (!status) return error ? <div role="alert" className="warning">{error}</div> : <div className="empty">正在读取更新状态…</div>;
  const {settings, latest, task, rollback, blocked, totp_enabled} = status;
  const disabled = busy || !!error;
  const locked = disabled || !totp_enabled || !!blocked;
  const info = [
    ["系统架构",status.os+" / "+status.arch], ["发布通道",settings.channel==="beta"?"Beta":"Release"],
    ["更新源",sourceName(settings.source)], ["发布时间",time(latest?.published_at)],
    ["更新包大小",size(latest?.size)], ["可用下载源",latest?.sources?.map(sourceName).join("、") || "-"],
  ];
  function open(next: UpdateDialog) {
    setFailure("");
    setNotice("");
    setDialog(next);
  }
  async function check() {
    setFailure("");
    setNotice("");
    try {
      const result = await request("check");
      if ("latest" in result && result.latest && !result.message) {
        setNotice(result.available ? "发现新版本 "+result.latest.tag+"。" : "当前已是最新版本。");
      }
    } catch (e) { setFailure(errText(e)); }
  }
  return <div className="motion-panel grid min-w-0 grid-cols-1 gap-4 text-sm [overflow-wrap:anywhere]">
    {(error || failure) && <p role="alert" className="warning">{error || failure}</p>}
    {notice && !error && <p role="status" className="text-(--good)">{notice}</p>}
    <section className="panel">
      <div className="flex flex-wrap items-center justify-between gap-4 p-4">
        <div className="flex flex-wrap gap-6">
          <div><p className="muted">当前版本</p><strong className="text-lg">{status.current}</strong></div>
          <div><p className="muted">最新版本</p><div className="flex flex-wrap items-center gap-2">
            <strong className="text-lg">{latest?.tag || "-"}</strong>
            {status.available ? <Badge>发现新版本</Badge> :
              latest && !status.message && !blocked && <Badge className="good-badge">已是最新版本</Badge>}
          </div></div>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="outline" disabled={disabled} onClick={()=>open({action:"settings"})}><Settings2/>更新设置</Button>
          <Button variant={status.available?"outline":"default"} disabled={disabled} onClick={check}>
            {checking ? <><LoaderCircle className="spin"/>正在检查…</> : <><Search/>检查更新</>}
          </Button>
          {rollback && <Button variant="outline" className="max-w-full" disabled={locked} onClick={()=>open({action:"rollback",version:rollback})}>
            <Undo2/><span className="truncate">回滚至 {rollback}</span>
          </Button>}
          {status.available && latest && <Button disabled={locked} onClick={()=>open({action:"install",version:latest.tag})}>
            <Download/>一键更新
          </Button>}
        </div>
      </div>
      <dl className="grid grid-cols-2 gap-4 border-t p-4 sm:grid-cols-3 xl:grid-cols-6">
        {info.map(([label, value])=><div key={label}><dt className="muted mb-1 text-xs">{label}</dt><dd>{value}</dd></div>)}
      </dl>
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 border-t px-4 py-3 text-xs">
        <span className="muted">上次检查：{status.checked_at ? time(status.checked_at) : "尚未检查"}</span>
        <span className="muted">自动检查：{settings.auto_check ? "启动时及每 6 小时" : "已关闭"}</span>
        {totp_enabled ? <span className="flex items-center gap-1 text-(--good)"><ShieldCheck size={15}/>已绑定身份验证器</span> :
          <Button size="sm" variant="outline" disabled={disabled} onClick={()=>open({action:"settings"})}><ShieldCheck/>绑定身份验证器</Button>}
      </div>
      {status.message && <p className="px-4 pb-3" role="status">{status.message}</p>}
      {blocked && <p className="px-4 pb-3 text-(--warn)" role="alert">{blocked}</p>}
    </section>
    {task && <TaskProgress task={task} running={running}/>}
    <div className="grid min-w-0 grid-cols-1 items-start gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(255px,1fr)]">
      <section className="panel">
        <div className="panel-head"><h2 className="panel-title"><FileText size={16}/>更新日志</h2></div>
        <div className="max-h-96 overflow-auto px-4 py-2">{latest?.notes ? <RichText text={latest.notes}/> : <p className="muted py-2">暂无更新日志</p>}</div>
      </section>
      <section className="panel">
        <div className="panel-head"><h2 className="panel-title"><Globe size={16}/>更新源状态</h2></div>
        {status.sources?.length ? <ul className="grid gap-3 p-4">{status.sources.map(source=><li key={source.name}>
          <div className="flex flex-wrap items-center gap-3">
            <strong className="mr-auto font-medium">{sourceName(source.name)}</strong>
            {source.error ? <span className="text-(--warn)">连接失败</span> : <span className="text-(--good)">已连接</span>}
            <span className="muted tabular-nums">{source.latency_ms} ms</span>
          </div>
          {source.error && <p className="mt-1 text-xs text-(--warn)">{source.error}</p>}
        </li>)}</ul> : <p className="muted p-4">暂无连接记录</p>}
      </section>
    </div>
    <UpdateHistory entries={status.history}/>
    {dialog && <UpdateSheet dialog={dialog} updates={updates} status={status} close={()=>setDialog(undefined)}
      saved={()=>setNotice("更新设置已保存。下次操作请使用新的验证码。")}/>}
  </div>;
}
