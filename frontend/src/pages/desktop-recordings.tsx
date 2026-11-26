import { useEffect, useRef, useState } from "react";
import { Circle, Film, Loader2, Pause, Play, Trash2 } from "lucide-react";
import type Guacamole from "guacamole-common-js";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { ErrorNotice } from "@/components/error-notice";
import { HostLink } from "@/components/host-link";
import { EmptyState, SkeletonRows } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { Checkbox } from "@/components/ui/checkbox";
import { Slider } from "@/components/ui/slider";

/* Remote desktop recordings: what an RDP session showed, kept by the panel
   while recording is on, listed and replayed here (administrators). */

export type DesktopRecording = { id: string; username: string; hostId: string; hostName: string; startedAt: string; endedAt?: string; bytes: number; truncated?: boolean; width?: number; height?: number };

/** "m:ss" or "h:mm:ss" for a position in milliseconds. */
export function clock(ms: number) {
  const total = Math.max(0, Math.floor(ms / 1000));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = String(total % 60).padStart(2, "0");
  return hours ? `${hours}:${String(minutes).padStart(2, "0")}:${seconds}` : `${minutes}:${seconds}`;
}

/** Tells whoever opens a desktop that the session is recorded. */
export function RecordingNotice() {
  const { tx } = useI18n();
  const status = useV8Query((signal) => v8Api.call<{ enabled: boolean }>("GET", "/api/v8/desktop/recording-status", undefined, { signal }), [], { passSignal: true, dedupKey: "desktop-recording-status" });
  if (!status.data?.enabled) return null;
  return <span className="inline-flex items-center gap-1 rounded-md bg-destructive/10 px-2 py-1 text-xs text-destructive" title={tx("管理员开启了远程桌面录屏：会话画面会被保存，键盘输入不会。", "An administrator turned on desktop recording: the picture of the session is kept, typing is not.")}><Circle className="h-2.5 w-2.5 fill-current" />{tx("录屏中", "Recording")}</span>;
}

export function DesktopRecordingsButton({ hostId }: { hostId?: string }) {
  const { tx } = useI18n();
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const [open, setOpen] = useState(false);
  if (session.data?.user?.role !== "admin") return null;
  return (
    <>
      <Button type="button" size="sm" variant="ghost" onClick={() => setOpen(true)}><Film className="h-3 w-3" />{tx("录屏", "Recordings")}</Button>
      {open && <DesktopRecordingsDialog hostId={hostId} onClose={() => setOpen(false)} />}
    </>
  );
}

function DesktopRecordingsDialog({ hostId, onClose }: { hostId?: string; onClose: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [allHosts, setAllHosts] = useState(!hostId);
  const [playing, setPlaying] = useState<DesktopRecording | null>(null);
  const [busy, setBusy] = useState(false);
  const query = !allHosts && hostId ? `?hostId=${encodeURIComponent(hostId)}` : "";
  const list = useV8Query((signal) => v8Api.call<{ enabled: boolean; recordings: DesktopRecording[] }>("GET", `/api/v8/desktop/recordings${query}`, undefined, { signal }), [query], { passSignal: true, dedupKey: `desktop-recordings${query}` });
  const items = list.data?.recordings || [];
  async function toggle(enabled: boolean) {
    if (enabled && !await confirm(tx("开启后，之后每个浏览器远程桌面（RDP）会话的画面都会保存在面板服务器上，保留 30 天，和终端录像一起最多占 2 GB；连接时会提示「录屏中」。键盘输入不会被记录。", "From now on, the picture of every browser remote desktop (RDP) session is kept on the panel server for 30 days, sharing 2 GB with terminal recordings; people connecting see \"Recording\". Typing is not recorded."), { title: tx("开启远程桌面录屏", "Record remote desktops"), confirmLabel: tx("开启", "Turn on") })) return;
    setBusy(true);
    try {
      await v8Api.call("PUT", "/api/v8/desktop/recording-settings", { enabled });
      list.reload();
    } catch (error) {
      toast(tx("保存失败", "Could not save"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  async function remove(item: DesktopRecording) {
    if (!await confirm(tx("删除 {h} 上 {u} 的这段录屏？无法恢复。", "Delete this recording of {u} on {h}? It cannot be undone.", { h: item.hostName, u: item.username }), { title: tx("删除录屏", "Delete recording"), confirmLabel: tx("删除", "Delete"), destructive: true })) return;
    try {
      await v8Api.call("DELETE", `/api/v8/terminal/recordings/${item.id}`);
      if (playing?.id === item.id) setPlaying(null);
      list.reload();
    } catch (error) {
      toast(tx("删除失败", "Could not delete"), errorMessage(error, t));
    }
  }
  return (
    <Dialog open onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="max-w-5xl">
        {confirmDialog}
        <DialogHeader>
          <DialogTitle>{tx("远程桌面录屏", "Remote desktop recordings")}</DialogTitle>
          <DialogDescription>{tx("浏览器里的 RDP 会话画面，不含键盘输入；用本机远程桌面客户端（mstsc）的连接不会录。", "The picture of browser RDP sessions, without typing; connections through the local Remote Desktop client (mstsc) are not recorded.")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2"><Checkbox disabled={busy || !list.data} checked={Boolean(list.data?.enabled)} onChange={(event) => void toggle(event.target.checked)} />{tx("录制新的远程桌面会话", "Record new desktop sessions")}</label>
            {hostId ? <label className="flex items-center gap-2 text-muted-foreground"><Checkbox checked={allHosts} onChange={(event) => setAllHosts(event.target.checked)} />{tx("全部主机", "All hosts")}</label> : null}
          </div>
          {playing && <RecordingPlayer key={playing.id} recording={playing} />}
          {list.error && !list.data ? <ErrorNotice error={list.error} onRetry={list.reload} compact />
            : list.loading && !list.data ? <SkeletonRows rows={3} />
            : !items.length ? <EmptyState title={tx("还没有录屏", "No recordings yet")} hint={list.data?.enabled ? tx("开启后的下一个浏览器 RDP 会话会出现在这里。", "The next browser RDP session shows here.") : tx("勾选上面的「录制新的远程桌面会话」后开始录制。", "Tick \"Record new desktop sessions\" above to start.")} className="py-6" />
            : (
              <ul className="divide-y rounded-lg border">
                {items.map((item) => (
                  <li key={item.id} className={`flex flex-wrap items-center gap-2 px-3 py-2 ${playing?.id === item.id ? "bg-accent" : ""}`}>
                    <HostLink hostId={item.hostId} name={item.hostName} className="font-medium" />
                    <span className="text-xs text-muted-foreground">{item.username} · {formatTimestamp(item.startedAt)}{item.endedAt ? ` · ${clock(Date.parse(item.endedAt) - Date.parse(item.startedAt))}` : tx(" · 进行中", " · in progress")} · {formatBytes(item.bytes)}{item.truncated ? tx(" · 超过大小上限，后半段未录", " · over the size limit, the rest was not kept") : ""}</span>
                    <span className="ml-auto flex gap-1">
                      <Button size="sm" variant="outline" disabled={!item.endedAt} onClick={() => setPlaying(item)}><Play className="h-3.5 w-3.5" />{tx("播放", "Play")}</Button>
                      <Button size="sm" variant="ghost" aria-label={tx("删除", "Delete")} onClick={() => void remove(item)}><Trash2 className="h-3.5 w-3.5" /></Button>
                    </span>
                  </li>
                ))}
              </ul>
            )}
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

function RecordingPlayer({ recording }: { recording: DesktopRecording }) {
  const { tx, t } = useI18n();
  const host = useRef<HTMLDivElement>(null);
  const player = useRef<InstanceType<typeof Guacamole.SessionRecording> | null>(null);
  const [state, setState] = useState<"loading" | "ready" | "error">("loading");
  const [error, setError] = useState("");
  const [position, setPosition] = useState(0);
  const [duration, setDuration] = useState(0);
  const [playingNow, setPlayingNow] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    let current: InstanceType<typeof Guacamole.SessionRecording> | null = null;
    let observer: ResizeObserver | null = null;
    const fit = () => {
      const element = host.current;
      const display = current?.getDisplay();
      if (!element || !display || !display.getWidth()) return;
      display.scale(Math.min(1, element.clientWidth / display.getWidth()));
    };
    Promise.all([
      import("guacamole-common-js"),
      fetch(`/api/v8/desktop/recordings/${recording.id}/stream`, { credentials: "same-origin", signal: controller.signal })
        .then((response) => { if (!response.ok) throw new Error(`HTTP ${response.status}`); return response.blob(); }),
    ])
      .then(([{ default: GuacamoleMod }, blob]) => {
        if (controller.signal.aborted) return;
        current = new GuacamoleMod.SessionRecording(blob);
        player.current = current;
        const display = current.getDisplay();
        display.onresize = fit;
        host.current?.replaceChildren(display.getElement());
        current.onprogress = (value) => setDuration(value);
        current.onload = () => { setDuration(current?.getDuration() || 0); setState("ready"); current?.play(); };
        current.onerror = (message) => { setError(message); setState("error"); };
        current.onplay = () => setPlayingNow(true);
        current.onpause = () => setPlayingNow(false);
        current.onseek = (value) => setPosition(value);
        if (host.current) { observer = new ResizeObserver(fit); observer.observe(host.current); }
      })
      .catch((reason) => { if (!controller.signal.aborted) { setError(errorMessage(reason, t)); setState("error"); } });
    return () => { controller.abort(); observer?.disconnect(); current?.pause(); current?.abort(); player.current = null; };
  }, [recording.id, t]);
  return (
    <div className="space-y-2 rounded-lg border bg-black/90 p-2">
      <div ref={host} className="relative flex min-h-[200px] justify-center overflow-hidden [&_canvas]:max-w-none" />
      {state === "loading" && <p className="flex items-center justify-center gap-2 py-2 text-xs text-white/70"><Loader2 className="h-4 w-4 animate-spin" />{tx("正在载入录屏…", "Loading the recording…")}</p>}
      {state === "error" && <p role="alert" className="py-2 text-center text-xs text-red-300">{tx("无法播放：{e}", "Cannot play: {e}", { e: error })}</p>}
      {state === "ready" && (
        <div className="flex items-center gap-2 px-1 text-xs text-white/80">
          <Button size="sm" variant="secondary" className="h-7 w-7 p-0" aria-label={playingNow ? tx("暂停", "Pause") : tx("播放", "Play")} onClick={() => (playingNow ? player.current?.pause() : player.current?.play())}>{playingNow ? <Pause className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5" />}</Button>
          <span className="num w-12 text-right">{clock(position)}</span>
          <Slider className="flex-1" min={0} max={Math.max(duration, 1)} value={Math.min(position, duration)} aria-label={tx("进度", "Position")} onChange={(event) => player.current?.seek(Number(event.target.value))} />
          <span className="num w-12">{clock(duration)}</span>
        </div>
      )}
    </div>
  );
}
