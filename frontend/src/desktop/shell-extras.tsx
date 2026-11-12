import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Fingerprint, Lock, RefreshCw, Upload } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { desktopPost } from "@/lib/desktop";
import { FileChannel } from "@/lib/file-channel";
import { helloProblem } from "@/desktop/client-dialogs";
import { LocalEdits } from "@/desktop/local-edits";
import { useNativeEvent, useNativeState } from "@/desktop/native";
import { PanelMark } from "@/desktop/panel-identity";
import { WindowControls } from "@/desktop/window-controls";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";

// What the client adds around the workbench: the lock screen, every panel at a
// glance, files dropped anywhere on a host's page, and local editing.

/** Covers the window while the client is locked; Windows Hello lets the person back. */
function LockScreen() {
  const { tx } = useI18n();
  const { locked } = useNativeState();
  const [asking, setAsking] = useState(false);
  const [problem, setProblem] = useState("");
  const [signingOut, setSigningOut] = useState(false);
  useNativeEvent("helloResult", (event) => {
    if (event.kind !== "unlock") return;
    setAsking(false);
    setProblem(event.result === "verified" ? "" : helloProblem(String(event.result), tx));
  });
  useEffect(() => {
    const root = document.getElementById("root");
    if (root) root.inert = locked;
    if (!locked) { setProblem(""); setSigningOut(false); }
    return () => { if (root) root.inert = false; };
  }, [locked]);
  if (!locked) return null;
  return createPortal(
    <div className="fixed inset-0 z-[300] flex flex-col items-center justify-center gap-4 bg-background/95 backdrop-blur-md" role="dialog" aria-modal="true" aria-label={tx("客户端已锁定", "The client is locked")}>
      <div className="absolute inset-x-0 top-0 flex h-10 justify-end" onMouseDown={(event) => { if (event.button === 0 && event.target === event.currentTarget) desktopPost({ t: "drag" }); }}><WindowControls /></div>
      <Lock className="h-10 w-10 text-muted-foreground" />
      <div className="text-center">
        <p className="text-lg font-semibold">{tx("Server Panel 已锁定", "Server Panel is locked")}</p>
        <p className="mt-1 text-sm text-muted-foreground">{tx("用 Windows Hello 确认身份后继续。", "Confirm it's you with Windows Hello to carry on.")}</p>
      </div>
      <Button autoFocus disabled={asking} onClick={() => { setAsking(true); setProblem(""); desktopPost({ t: "unlock" }); }}><Fingerprint className="h-4 w-4" />{asking ? tx("请在弹出的窗口中确认…", "Confirm in the window that opened…") : tx("解锁", "Unlock")}</Button>
      {problem && <p role="alert" className="max-w-sm text-center text-sm text-destructive">{problem}</p>}
      {signingOut
        ? <div className="flex items-center gap-2 text-sm"><span>{tx("退出所有面板的登录并解锁？", "Sign out of every panel and unlock?")}</span><Button size="sm" variant="destructive" onClick={() => desktopPost({ t: "lockSignOut" })}>{tx("退出登录", "Sign out")}</Button><Button size="sm" variant="outline" onClick={() => setSigningOut(false)}>{tx("取消", "Cancel")}</Button></div>
        : <PlainButton type="button" className="text-xs text-muted-foreground underline-offset-2 hover:underline" onClick={() => setSigningOut(true)}>{tx("无法使用 Windows Hello？退出登录后重新登录", "Can't use Windows Hello? Sign out and sign in again")}</PlainButton>}
    </div>,
    document.body,
  );
}

type PanelSummary = { id: string; name: string; url: string; icon?: string; status: "ok" | "signedOut" | "unreachable"; hosts: number; online: number; alerts: number; current: boolean };

/** Every panel this client knows, how its hosts are and what is firing. */
function Overview() {
  const { tx } = useI18n();
  const [open, setOpen] = useState(false);
  const [panels, setPanels] = useState<PanelSummary[] | null>(null);
  const ask = () => { setPanels(null); desktopPost({ t: "overview" }); };
  useNativeEvent("openOverview", () => { setOpen(true); ask(); });
  useNativeEvent("overview", (event) => setPanels(Array.isArray(event.panels) ? event.panels as PanelSummary[] : []));
  useEffect(() => {
    const show = () => { setOpen(true); ask(); };
    window.addEventListener("server-panel:overview", show);
    return () => window.removeEventListener("server-panel:overview", show);
  }, []);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{tx("所有面板", "All panels")}</DialogTitle>
          <DialogDescription>{tx("每个面板的主机在线情况和正在触发的告警。", "Each panel's hosts online and alerts firing.")}</DialogDescription>
        </DialogHeader>
        <ul className="mt-2 divide-y rounded-md border">
          {!panels && <li className="p-3 text-sm text-muted-foreground">{tx("正在询问各个面板…", "Asking each panel…")}</li>}
          {panels?.map((panel) => (
            <li key={panel.id} className="flex items-center gap-3 p-3">
              <PanelMark icon={panel.icon} size={20} />
              <div className="min-w-0 flex-1">
                <p className="truncate text-body-sm font-medium">{panel.name}{panel.current && <span className="ml-1.5 text-xs font-normal text-muted-foreground">{tx("（当前）", "(this one)")}</span>}</p>
                <p className="truncate text-xs text-muted-foreground">
                  {panel.status === "ok" ? tx("主机 {online}/{total} 在线", "{online}/{total} hosts online", { online: panel.online, total: panel.hosts })
                    : panel.status === "signedOut" ? tx("未登录", "Not signed in") : tx("连不上", "Can't be reached")}
                </p>
              </div>
              {panel.status === "ok" && <span className={panel.alerts ? "rounded bg-destructive/10 px-1.5 py-0.5 text-xs text-destructive" : "text-xs text-muted-foreground"}>{panel.alerts ? tx("{n} 条告警", "{n} alerts", { n: panel.alerts }) : tx("无告警", "No alerts")}</span>}
              {!panel.current && <Button size="sm" variant="outline" onClick={() => { setOpen(false); desktopPost({ t: "openPanel", id: panel.id }); }}>{tx("打开", "Open")}</Button>}
            </li>
          ))}
        </ul>
        <div className="mt-3 flex justify-end"><Button size="sm" variant="ghost" onClick={ask}><RefreshCw className="h-3.5 w-3.5" />{tx("刷新", "Refresh")}</Button></div>
      </DialogContent>
    </Dialog>
  );
}

const lastFolderKey = "server-panel-drop-folder";

function rememberedFolder(hostId: string) {
  try { return (JSON.parse(window.localStorage.getItem(lastFolderKey) || "{}") as Record<string, string>)[hostId] || ""; } catch { return ""; }
}

function rememberFolder(hostId: string, folder: string) {
  try {
    const all = JSON.parse(window.localStorage.getItem(lastFolderKey) || "{}") as Record<string, string>;
    all[hostId] = folder;
    window.localStorage.setItem(lastFolderKey, JSON.stringify(all));
  } catch { /* optional */ }
}

/** Files dropped on any page of a host go to a folder on that host. */
function DropUpload({ hostId, hostName }: { hostId?: string; hostName?: string }) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [files, setFiles] = useState<File[] | null>(null);
  const [folder, setFolder] = useState("");
  const [progress, setProgress] = useState<number | null>(null);
  const [problem, setProblem] = useState("");
  const [hovering, setHovering] = useState(false);
  const cancelled = useRef(false);
  const target = useRef<{ hostId: string; hostName: string } | null>(null);
  const latest = useRef({ hostId, hostName });
  latest.current = { hostId, hostName };

  useEffect(() => {
    let depth = 0;
    const hasFiles = (event: DragEvent) => Boolean(event.dataTransfer?.types.includes("Files"));
    const enter = (event: DragEvent) => { if (hasFiles(event) && latest.current.hostId) { depth += 1; setHovering(true); } };
    const leave = (event: DragEvent) => { if (hasFiles(event)) { depth = Math.max(0, depth - 1); if (!depth) setHovering(false); } };
    // Pages that take files themselves (the file manager) handle the drop first.
    const drop = (event: DragEvent) => {
      depth = 0;
      setHovering(false);
      if (!hasFiles(event)) return;
      const handled = event.defaultPrevented;
      event.preventDefault();
      const { hostId: id, hostName: name } = latest.current;
      const dropped = Array.from(event.dataTransfer?.files || []).filter((file) => file.size > 0 || file.type);
      if (handled || !id || !dropped.length) return;
      target.current = { hostId: id, hostName: name || id };
      setFolder(rememberedFolder(id));
      setProblem("");
      setProgress(null);
      setFiles(dropped);
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", drop);
    return () => { window.removeEventListener("dragenter", enter); window.removeEventListener("dragleave", leave); window.removeEventListener("drop", drop); };
  }, []);

  // Without a remembered folder, the host's first root is a place to start.
  useEffect(() => {
    if (!files || folder || !target.current) return;
    const channel = new FileChannel(target.current.hostId);
    void channel.request({ action: "drives" }).then((roots) => {
      const list = Object.values(roots).filter((item): item is string => typeof item === "string");
      setFolder((value) => value || (list[0] === "/" || !list.length ? "/tmp" : list[0]));
    }).catch(() => setFolder((value) => value || "/tmp")).finally(() => channel.close());
  }, [files]); // eslint-disable-line react-hooks/exhaustive-deps

  const send = async () => {
    const where = folder.trim();
    if (!files || !target.current || !where) return;
    cancelled.current = false;
    setProblem("");
    setProgress(0);
    const total = files.reduce((sum, file) => sum + file.size, 0) || 1;
    let done = 0;
    const channel = new FileChannel(target.current.hostId);
    try {
      for (const file of files) {
        const ok = await channel.upload(file, where, (part) => setProgress((done + part * file.size) / total), () => cancelled.current);
        if (!ok) { setProgress(null); return; }
        done += file.size;
      }
      rememberFolder(target.current.hostId, where);
      toast(tx("已上传 {n} 个文件", "{n} files uploaded", { n: files.length }), tx("到 {host} 的 {folder}", "to {folder} on {host}", { host: target.current.hostName, folder: where }));
      setFiles(null);
    } catch (value) {
      setProblem(value instanceof Error ? value.message : String(value));
    } finally {
      setProgress(null);
      channel.close();
    }
  };

  return (
    <>
      {hovering && hostId && createPortal(
        <div className="pointer-events-none fixed inset-x-0 bottom-10 z-[90] flex justify-center"><div className="flex items-center gap-2 rounded-full border bg-card px-4 py-2 text-sm shadow-lg"><Upload className="h-4 w-4" />{tx("松开即可上传到 {host}", "Drop to upload to {host}", { host: hostName || hostId })}</div></div>,
        document.body,
      )}
      <Dialog open={Boolean(files)} onOpenChange={(open) => { if (!open) { cancelled.current = true; setFiles(null); } }}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{tx("上传到 {host}", "Upload to {host}", { host: target.current?.hostName || "" })}</DialogTitle>
            <DialogDescription>{files?.length === 1 ? files[0].name : tx("{n} 个文件", "{n} files", { n: files?.length || 0 })} · {tx("同名文件会被覆盖", "Files with the same name are replaced")}</DialogDescription>
          </DialogHeader>
          <form className="mt-3 space-y-3" onSubmit={(event) => { event.preventDefault(); void send(); }}>
            <label className="block text-body-sm">
              <span className="text-muted-foreground">{tx("目标文件夹", "Folder")}</span>
              <Input autoFocus value={folder} spellCheck={false} disabled={progress !== null} className="mt-1 h-9 w-full rounded-md border bg-background px-2 font-mono text-body-sm" onChange={(event) => setFolder(event.target.value)} />
            </label>
            {progress !== null && <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className="h-full bg-primary transition-[width]" style={{ width: `${Math.round(progress * 100)}%` }} /></div>}
            {problem && <p role="alert" className="text-xs text-destructive">{problem}</p>}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => { cancelled.current = true; if (progress === null) setFiles(null); }}>{tx("取消", "Cancel")}</Button>
              <Button type="submit" disabled={!folder.trim() || progress !== null}>{progress !== null ? `${Math.round(progress * 100)}%` : tx("上传", "Upload")}</Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}

export function ShellExtras({ hostId, hostName }: { hostId?: string; hostName?: string }) {
  return (
    <>
      <LockScreen />
      <Overview />
      <DropUpload hostId={hostId} hostName={hostName} />
      <LocalEdits />
    </>
  );
}
