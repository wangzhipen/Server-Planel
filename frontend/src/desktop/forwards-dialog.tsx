import { useEffect, useRef, useState } from "react";
import { Copy, Plus, Trash2 } from "lucide-react";
import { useDesktopRequest } from "@/lib/desktop-request";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { useV8Query } from "@/hooks/use-v8-query";
import { desktopPost } from "@/lib/desktop";
import { copyText } from "@/lib/clipboard";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useNativeState, type ForwardState } from "@/desktop/native";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import "@/i18n/pages/inspection-fixes";

/* Port forwarding: a port on this computer reaches a port on a host (or
   on the host's network) through the panel, so local tools such as a
   database client connect to services the host does not expose. */

type HostOption = { id: string; name?: string; address?: string; enabled?: boolean };
type Draft = { id: string; hostId: string; name: string; target: string; port: string; localPort: string };

/** Common services, to fill the port in one click. */
export const FORWARD_PRESETS: Array<[string, number]> = [["MySQL", 3306], ["PostgreSQL", 5432], ["Redis", 6379], ["MongoDB", 27017], ["RDP", 3389], ["HTTP", 80], ["SSH", 22]];

/** The draft as the program expects it, or why it is not usable yet. */
export function forwardFromDraft(draft: Draft, hosts: HostOption[]): { forward?: Omit<ForwardState, "listening" | "active" | "total" | "error">; problem?: "host" | "port" | "localPort" | "target" } {
  const host = hosts.find((item) => item.id === draft.hostId);
  if (!host) return { problem: "host" };
  const port = Number(draft.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return { problem: "port" };
  const localPort = draft.localPort.trim() ? Number(draft.localPort) : 0;
  if (!Number.isInteger(localPort) || (localPort !== 0 && (localPort < 1024 || localPort > 65535))) return { problem: "localPort" };
  const target = draft.target.trim();
  if (target && !/^[0-9A-Fa-f.:[\]]{1,45}$/.test(target)) return { problem: "target" };
  return { forward: { id: draft.id, hostId: host.id, hostName: host.name || host.address || host.id, name: draft.name.trim(), target, port, localPort, enabled: true } };
}

/** Forwards as shareable JSON: what they point at, not their state. */
export function exportForwards(forwards: ForwardState[]) {
  return JSON.stringify({ kind: "server-panel-forwards", forwards: forwards.map(({ hostId, hostName, name, target, port, localPort }) => ({ hostId, hostName, name, target, port, localPort })) }, null, 2);
}

/** Forwards from exported JSON whose host exists on this panel; they start off. */
export function importForwards(text: string, hosts: HostOption[]) {
  let data: unknown;
  try { data = JSON.parse(text); } catch { return []; }
  const list = (data as { forwards?: unknown })?.forwards;
  if (!Array.isArray(list)) return [];
  return list.slice(0, 50).flatMap((raw) => {
    const item = raw as Record<string, unknown>;
    const result = forwardFromDraft({ id: "", hostId: String(item.hostId || ""), name: String(item.name || ""), target: String(item.target || ""), port: String(item.port || ""), localPort: item.localPort ? String(item.localPort) : "" }, hosts);
    return result.forward ? [{ ...result.forward, enabled: false }] : [];
  });
}

export function ForwardsDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, tx } = useI18n();
  const request = useDesktopRequest();
  const { forwards } = useNativeState();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }), [open], { enabled: open, passSignal: true, dedupKey: "hosts-list" });
  const hostOptions = ((hosts.data?.hosts || []) as HostOption[]).filter((item) => item.enabled !== false);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [problem, setProblem] = useState("");
  const [importing, setImporting] = useState<string | null>(null);
  const [notice, setNotice] = useState("");
  const problems: Record<string, string> = { host: tx("请选择主机", "Choose a host"), port: tx("目标端口为 1–65535", "The target port is 1–65535"), localPort: tx("本机端口为 1024–65535，留空自动分配", "The local port is 1024–65535, or empty to pick one"), target: tx("目标地址只能是 IP（留空表示主机本身）", "The target must be an IP address (empty for the host itself)") };
  const save = () => {
    if (!draft) return;
    const result = forwardFromDraft(draft, hostOptions);
    if (!result.forward) { setProblem(problems[result.problem || "host"]); return; }
    request({ t: "forwardSave", forward: result.forward });
    setDraft(null);
    setProblem("");
  };
  return (
    <Dialog open={open} onOpenChange={(value) => { if (!value) setDraft(null); onOpenChange(value); }}>
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <DialogTitle>{tx("端口转发", "Port forwarding")}</DialogTitle>
          <DialogDescription>{tx("把主机上的端口映射到本机 127.0.0.1，经面板加密转发，本地的数据库工具等可以直接连。只在这台电脑上生效，需要管理员账号。", "Maps a port on a host to 127.0.0.1 on this computer through the panel, so local tools such as a database client connect directly. Only on this computer; needs an administrator account.")}</DialogDescription>
        </DialogHeader>
        {draft ? (
          <form className="grid gap-3 sm:grid-cols-2" onSubmit={(event) => { event.preventDefault(); save(); }}>
            <label className="space-y-1 text-sm sm:col-span-2"><span className="text-muted-foreground">{tx("主机", "Host")}</span>
              <Select value={draft.hostId} onChange={(event) => setDraft({ ...draft, hostId: event.target.value })} className="h-9 w-full rounded-md border bg-background px-2 text-sm">
                <option value="">{tx("选择主机", "Choose a host")}</option>
                {hostOptions.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}
              </Select>
            </label>
            <div className="flex flex-wrap gap-1.5 sm:col-span-2">{FORWARD_PRESETS.map(([name, port]) => <PlainButton key={name} type="button" onClick={() => setDraft({ ...draft, port: String(port), name: draft.name || name })} className={cn("rounded-md border px-2 py-0.5 text-xs", draft.port === String(port) ? "border-primary text-primary" : "text-muted-foreground hover:bg-muted")}>{name} {port}</PlainButton>)}</div>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("目标端口", "Target port")}</span><Input inputMode="numeric" value={draft.port} onChange={(event) => setDraft({ ...draft, port: event.target.value })} className="h-9 w-full rounded-md border bg-background px-3 text-sm" /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("本机端口（留空自动分配）", "Local port (empty: pick one)")}</span><Input inputMode="numeric" value={draft.localPort} onChange={(event) => setDraft({ ...draft, localPort: event.target.value })} className="h-9 w-full rounded-md border bg-background px-3 text-sm" /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("目标地址（留空为主机本身）", "Target address (empty: the host itself)")}</span><Input value={draft.target} placeholder={t("inspectionFixes.forwardTargetExample")} onChange={(event) => setDraft({ ...draft, target: event.target.value })} className="h-9 w-full rounded-md border bg-background px-3 text-sm" /></label>
            <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("名称", "Name")}</span><Input value={draft.name} maxLength={80} onChange={(event) => setDraft({ ...draft, name: event.target.value })} className="h-9 w-full rounded-md border bg-background px-3 text-sm" /></label>
            {problem && <p role="alert" className="text-xs text-destructive sm:col-span-2">{problem}</p>}
            <div className="flex justify-end gap-2 sm:col-span-2">
              <Button type="button" variant="outline" onClick={() => { setDraft(null); setProblem(""); }}>{tx("取消", "Cancel")}</Button>
              <Button type="submit">{tx("保存并开启", "Save and start")}</Button>
            </div>
          </form>
        ) : (
          <div className="space-y-3">
            <div className="flex flex-wrap gap-2">
              <Button size="sm" onClick={() => setDraft({ id: "", hostId: "", name: "", target: "", port: "", localPort: "" })}><Plus className="h-4 w-4" />{tx("新建转发", "New forward")}</Button>
              {forwards.length > 0 && <Button size="sm" variant="outline" onClick={() => { void copyText(exportForwards(forwards)); setNotice(tx("已复制 {n} 个转发的配置", "Copied the settings of {n} forwards", { n: forwards.length })); }}>{tx("导出配置", "Export")}</Button>}
              <Button size="sm" variant="outline" onClick={() => { setImporting(""); setNotice(""); }}>{tx("导入配置", "Import")}</Button>
            </div>
            {importing !== null && (
              <div className="space-y-2 rounded-lg border p-3">
                <Textarea value={importing} rows={5} onChange={(event) => setImporting(event.target.value)} placeholder={tx("粘贴导出的配置", "Paste exported settings")} className="w-full rounded-md border bg-background px-3 py-2 font-mono text-xs" />
                <div className="flex justify-end gap-2">
                  <Button size="sm" variant="outline" onClick={() => setImporting(null)}>{tx("取消", "Cancel")}</Button>
                  <Button size="sm" disabled={!importing.trim()} onClick={() => { const items = importForwards(importing, hostOptions); items.forEach((forward) => request({ t: "forwardSave", forward })); setNotice(items.length ? tx("已导入 {n} 个转发，默认关闭，确认后再逐个开启", "Imported {n} forwards, off until you turn them on", { n: items.length }) : tx("没有可导入的转发（主机需在这个面板上）", "Nothing to import (the hosts must be on this panel)")); setImporting(null); }}>{tx("导入", "Import")}</Button>
                </div>
              </div>
            )}
            {notice && <p className="text-xs text-muted-foreground">{notice}</p>}
            {!forwards.length && <p className="py-6 text-center text-sm text-muted-foreground">{tx("还没有端口转发", "No port forwards yet")}</p>}
            <div className="divide-y rounded-lg border">
              {forwards.map((item) => {
                const local = `127.0.0.1:${item.localPort || "—"}`;
                return (
                  <div key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
                    <span className={cn("status-dot")} data-status={!item.enabled ? "unknown" : item.error ? "offline" : item.listening ? "online" : "unknown"} />
                    <span className="min-w-0 flex-1">
                      <span className="font-medium">{item.name || `${item.hostName || item.hostId}:${item.port}`}</span>
                      <span className="block text-xs text-muted-foreground">{local} → {item.hostName || item.hostId}{item.target ? ` → ${item.target}` : ""}:{item.port}{item.enabled && item.listening ? ` · ${tx("连接 {n} 个", "{n} connections", { n: item.active })}${item.latencyMs ? ` · ${item.latencyMs} ms` : ""}` : ""}</span>
                      {item.enabled && item.error && <span className="block text-xs text-destructive">{item.error}</span>}
                    </span>
                    {item.listening && <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={tx("复制本机地址", "Copy the local address")} title={tx("复制本机地址", "Copy the local address")} onClick={() => void copyText(local)}><Copy className="h-3.5 w-3.5" /></Button>}
                    <PlainButton type="button" role="switch" aria-checked={item.enabled} aria-label={tx("开启", "On")} className={cn("dt-switch", item.enabled && "dt-switch-on")} onClick={() => desktopPost({ t: "forwardToggle", id: item.id, on: !item.enabled })} />
                    <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={tx("删除", "Delete")} onClick={() => desktopPost({ t: "forwardDelete", id: item.id })}><Trash2 className="h-3.5 w-3.5" /></Button>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** The forward a host's RDP port gets, one per host. */
export function rdpForwardID(hostId: string) {
  return "rdp-" + hostId.replace(/[^A-Za-z0-9-]/g, "").slice(-36);
}

/** Windows Remote Desktop through a forward: works for hosts this computer
 * cannot reach, and keeps mstsc's multiple monitors and local drives. */
/** Monitors and drives for Windows Remote Desktop, remembered on this computer. */
export type RdpOptions = { multimon: boolean; drives: boolean };

export function RdpOptionsPicker({ value, onChange }: { value: RdpOptions; onChange: (value: RdpOptions) => void }) {
  const { tx } = useI18n();
  return (
    <span className="inline-flex flex-wrap items-center gap-3">
      <label className="inline-flex items-center gap-1"><Checkbox checked={value.multimon} onChange={(event) => onChange({ ...value, multimon: event.target.checked })} />{tx("使用所有显示器", "Use all monitors")}</label>
      <label className="inline-flex items-center gap-1"><Checkbox checked={value.drives} onChange={(event) => onChange({ ...value, drives: event.target.checked })} />{tx("映射本机磁盘", "Share local drives")}</label>
    </span>
  );
}

export function ForwardedRdpButton({ hostId, hostName, port, options }: { hostId: string; hostName: string; port: number; options: RdpOptions }) {
  const { tx } = useI18n();
  const request = useDesktopRequest();
  const { forwards } = useNativeState();
  const [waiting, setWaiting] = useState(0);
  const id = rdpForwardID(hostId);
  const forward = forwards.find((item) => item.id === id);
  // The state from before the click says nothing about this attempt.
  const before = useRef<ForwardState | undefined>(undefined);
  useEffect(() => {
    if (!waiting) return;
    if (forward !== before.current && forward?.listening && forward.localPort > 0) {
      request({ t: "mstsc", address: `127.0.0.1:${forward.localPort}`, ...options });
      setWaiting(0);
      return;
    }
    if (forward !== before.current && forward?.error) {
      setWaiting(0);
      return;
    }
    const timer = window.setTimeout(() => setWaiting(0), Math.max(0, waiting + 15000 - Date.now()));
    return () => window.clearTimeout(timer);
  }, [waiting, forward, options, request]);
  const open = () => {
    before.current = forward;
    request({ t: "forwardSave", forward: { id, hostId, hostName, name: `RDP · ${hostName}`, target: "", port, localPort: forward?.localPort || 0, enabled: true } }, () => setWaiting(0));
    setWaiting(Date.now());
  };
  return (
    <span className="inline-flex flex-wrap items-center gap-2">
      <Button type="button" size="sm" variant="outline" disabled={Boolean(waiting)} onClick={open}>{waiting ? tx("正在建立转发…", "Setting up the forward…") : tx("经面板转发用 Windows 远程桌面打开", "Open in Windows Remote Desktop through the panel")}</Button>
      {forward?.error && !waiting && <span className="text-destructive">{forward.error}</span>}
    </span>
  );
}
