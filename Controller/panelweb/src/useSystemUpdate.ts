import { useEffect, useRef, useState } from "react";
import { api, errText } from "./api";

export type UpdateTask = {
  action: "install" | "rollback"; version: string; phase: string; progress: number;
  error: string; started_at: string; finished_at: string; source: string; actor: string;
};
export type UpdateStatus = {
  current: string; os: string; arch: string; blocked: string;
  settings: {source: string; channel: string; auto_check: boolean};
  checked_at: string; checking: boolean; available: boolean; message: string;
  latest?: {tag: string; notes: string; published_at: string; size: number; sources: string[]};
  sources: {name: string; latency_ms: number; error: string}[];
  task?: UpdateTask; history: UpdateTask[]; rollback: string; totp_enabled: boolean;
};
type Action = "read" | "check" | "enroll" | "settings" | "install" | "rollback";

// The sidebar and page share one snapshot. A lost write response can only trigger a read.
export function useSystemUpdate(enabled: boolean, visible: boolean) {
  const [status, setStatus] = useState<UpdateStatus>();
  const [pending, setPending] = useState<Action>();
  const [error, setError] = useState("");
  const live = useRef(false), inFlight = useRef(false), lastRead = useRef(0);
  const running = !!status?.task && !["failed", "reverted", "success"].includes(status.task.phase);
  const checking = pending === "check" || !!status?.checking;
  const busy = !!pending || running || checking;

  async function request(action: Action, body: unknown = {}) {
    if (inFlight.current || (action !== "read" && (running || checking || error))) {
      throw Error("暂时无法执行此操作，请刷新状态后重试。");
    }
    inFlight.current = true;
    setPending(action);
    try {
      if (action === "enroll") {
        const result = await api<{secret: string}>("system-update/enroll", "POST", {});
        if (!result?.secret) throw Error("未获取到绑定密钥，请重试。");
        return result;
      }
      const next = action === "read" ? await api<UpdateStatus>("system-update")
        : await api<UpdateStatus>("system-update/"+action, action === "settings" ? "PUT" : "POST", body);
      if (!next?.settings) throw Error("控制器未返回有效的更新状态。");
      if (live.current) {
        lastRead.current = Date.now();
        setStatus(next);
        setError("");
        if ((running || action === "install" || action === "rollback" || status && status.current !== next.current)
          && next.task?.phase === "success") window.location.reload();
      }
      return next;
    } finally {
      inFlight.current = false;
      if (live.current) setPending(undefined);
    }
  }

  async function refresh() {
    if (inFlight.current || !live.current) return;
    try { await request("read"); }
    catch (e) {
      if (live.current) setError(running ? "控制器暂时断开，正在重新连接…" : errText(e));
    }
  }

  useEffect(() => {
    live.current = true;
    return () => { live.current = false; };
  }, []);
  useEffect(() => {
    if (enabled && Date.now() - lastRead.current > 15000) void refresh();
  }, [enabled, visible]);
  useEffect(() => {
    if (!enabled || pending) return;
    const delay = running || checking ? 2000 : error || visible ? 30000 : 300000;
    const timer = window.setTimeout(refresh, delay);
    return () => clearTimeout(timer);
  }, [enabled, visible, pending, running, checking, status, error]);

  return {status, pending, error, running, checking, busy, request, refresh};
}
