import { useState } from "react";
import { ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { errText } from "./api";
import type { UpdateStatus, useSystemUpdate } from "./useSystemUpdate";

export type UpdateDialog = {action:"settings"} | {action:"install" | "rollback"; version:string};

export function UpdateSheet({dialog, updates, status, close, saved}: {
  dialog: UpdateDialog; updates: ReturnType<typeof useSystemUpdate>; status: UpdateStatus;
  close:()=>void; saved:()=>void;
}) {
  const {request, pending, running, busy, refresh} = updates;
  const [settings, setSettings] = useState(status.settings);
  const [secret, setSecret] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const configuring = dialog.action==="settings", installing = dialog.action==="install";
  const enrolling = configuring && !status.totp_enabled;
  const needsSecret = enrolling && !secret;
  const submitting = !!pending && pending!=="read";
  const title = configuring ? "更新设置" : (installing ? "更新至 " : "回滚至 ")+dialog.version;
  const label = needsSecret ? "获取绑定密钥" : configuring ? (enrolling ? "绑定并保存" : "保存设置") : installing ? "确认更新" : "确认回滚";
  const target = installing ? status.available && status.latest?.tag : status.rollback;
  const changed = !configuring && (target !== dialog.version || !!status.blocked || !status.totp_enabled);
  const disabled = busy || !!updates.error || changed || (!needsSecret && !/^[0-9]{6}$/.test(code));
  async function submit() {
    if (disabled) return;
    setError("");
    setCode("");
    try {
      if (needsSecret) {
        const result = await request("enroll");
        if ("secret" in result) setSecret(result.secret);
        return;
      }
      if (configuring) {
        await request("settings", {...settings, code});
        saved();
      } else {
        await request(dialog.action, {version:dialog.version, code});
      }
      close();
    } catch (e) {
      setError(errText(e));
      void refresh();
    }
  }
  const problem = running ? "已有任务在执行，请关闭窗口查看进度。" : changed ? "更新状态已变化，请重新确认版本。" : updates.error || error;
  return <Sheet open onOpenChange={open=>{if (!open && !submitting) close();}}>
    <SheetContent className="w-full overflow-y-auto [overflow-wrap:anywhere]" showCloseButton={!submitting}>
      <SheetHeader>
        <SheetTitle className="pr-5">{title}</SheetTitle>
        <SheetDescription>{configuring ? "更新设置、安装与回滚均需验证本机控制器的动态验证码。" :
          "当前版本为 "+status.current+"。操作时控制器服务将短暂重启，完成后页面会自动刷新。"}</SheetDescription>
      </SheetHeader>
      <form className="flex flex-1 flex-col gap-5 px-4 text-sm" onSubmit={event=>{event.preventDefault(); void submit();}}>
        {configuring && <>
          <div className="form-field">
            <label htmlFor="update-source">更新源</label>
            <NativeSelect id="update-source" disabled={submitting} value={settings.source} onChange={event=>setSettings({...settings,source:event.target.value})}>
              <NativeSelectOption value="auto">自动（CNB 优先，GitHub 备用）</NativeSelectOption>
              <NativeSelectOption value="cnb">CNB</NativeSelectOption>
              <NativeSelectOption value="github">GitHub</NativeSelectOption>
            </NativeSelect>
          </div>
          <div className="form-field">
            <label htmlFor="update-channel">发布通道</label>
            <NativeSelect id="update-channel" disabled={submitting} value={settings.channel} onChange={event=>setSettings({...settings,channel:event.target.value})}>
              <NativeSelectOption value="release">Release（正式版）</NativeSelectOption>
              <NativeSelectOption value="beta">Beta（正式版和测试版）</NativeSelectOption>
            </NativeSelect>
          </div>
          <div className="flex items-center justify-between gap-3">
            <div><label htmlFor="auto-check" className="font-medium">自动检查更新</label>
              <p className="muted mt-1 text-xs">启动时及每 6 小时检查一次，不会自动安装。</p>
            </div>
            <Switch id="auto-check" disabled={submitting} checked={settings.auto_check} onCheckedChange={auto_check=>setSettings({...settings, auto_check})}/>
          </div>
          <div className="flex items-center gap-2 border-t pt-4 font-medium"><ShieldCheck size={16}/>{enrolling?"绑定身份验证器":"身份验证"}</div>
        </>}
        {enrolling && secret && <div className="grid gap-2">
          <p>在身份验证器中添加基于时间的密钥（TOTP），然后输入生成的验证码。</p>
          <code className="select-all break-all rounded bg-muted p-3">{secret}</code>
        </div>}
        {!needsSecret && <div className="form-field">
          <label htmlFor="update-code">身份验证器验证码</label>
          <Input id="update-code" value={code} onChange={event=>setCode(event.target.value)}
            autoComplete="one-time-code" inputMode="numeric" maxLength={6} pattern="[0-9]{6}" placeholder="6 位数字" required disabled={submitting}/>
        </div>}
        {problem && <p role="alert" className="warning">{problem}</p>}
        <SheetFooter className="px-0">
          <Button type="submit" disabled={disabled}>{submitting?"正在提交…":label}</Button>
          <Button type="button" variant="outline" onClick={close} disabled={submitting}>取消</Button>
        </SheetFooter>
      </form>
    </SheetContent>
  </Sheet>;
}
