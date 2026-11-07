import { useEffect, useRef, useState } from "react";
import { Loader2, Pause, Play, Trash2 } from "lucide-react";
import { Terminal as XTerm } from "@xterm/xterm";
import { appPath } from "@/app/routes";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";

export { BatchExecDialog } from "@/pages/batch-exec-dialog";

type Recording = { id: string; username: string; hostId: string; hostName: string; startedAt: string; endedAt?: string; bytes: number; truncated?: boolean };

/** RecordingsDialog: recorded terminal sessions (output only), played back with their timing. */
export function RecordingsDialog({ open, onOpenChange, hostId }: { open: boolean; onOpenChange: (open: boolean) => void; hostId?: string }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [items, setItems] = useState<Recording[] | null>(null);
  // null until the setting has loaded, so the box never shows a guess.
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [allHosts, setAllHosts] = useState(false);
  const [playing, setPlaying] = useState<Recording | null>(null);
  const load = () => {
    v8Api.call<{ recordings: Recording[]; enabled: boolean }>("GET", `/api/v8/terminal/recordings${!allHosts && hostId ? `?hostId=${encodeURIComponent(hostId)}` : ""}`)
      .then((response) => { setItems(response.recordings || []); setEnabled(response.enabled); })
      .catch((failure) => { setItems([]); toast(tx("读取失败", "Load failed"), errorMessage(failure, t)); });
  };
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { if (open) load(); }, [open, allHosts, hostId]);
  async function toggle(value: boolean) {
    try {
      await v8Api.call("PUT", "/api/v8/terminal/recording-settings", { enabled: value });
      setEnabled(value);
    } catch (failure) {
      toast(tx("保存失败", "Save failed"), errorMessage(failure, t));
    }
  }
  async function remove(item: Recording) {
    if (!window.confirm(tx("删除这段录像？", "Delete this recording?"))) return;
    try {
      await v8Api.call("DELETE", `/api/v8/terminal/recordings/${item.id}`);
      if (playing?.id === item.id) setPlaying(null);
      load();
    } catch (failure) {
      toast(tx("删除失败", "Delete failed"), errorMessage(failure, t));
    }
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-4xl">
        <DialogHeader>
          <DialogTitle>{tx("终端录像", "Terminal recordings")}</DialogTitle>
          <DialogDescription>{tx("记录网页终端里主机输出的内容和时间（不记录键盘输入，密码不会被录下），保留 30 天。", "What hosts printed in the web terminal, with timing (keystrokes are not recorded, so passwords stay out); kept for 30 days.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-4 text-sm">
            <label className="flex items-center gap-2"><input type="checkbox" checked={enabled === true} disabled={enabled === null} onChange={(event) => void toggle(event.target.checked)} />{tx("录制新的终端会话", "Record new terminal sessions")}</label>
            {hostId && <label className="flex items-center gap-2"><input type="checkbox" checked={allHosts} onChange={(event) => setAllHosts(event.target.checked)} />{tx("显示所有主机", "All hosts")}</label>}
          </div>
          {playing && <CastPlayer key={playing.id} recording={playing} />}
          <ul className="max-h-72 divide-y overflow-y-auto rounded-md border text-sm">
            {items === null ? <li className="p-4"><Loader2 className="mx-auto h-5 w-5 animate-spin text-muted-foreground" /></li> : !items.length ? <li className="p-4 text-center text-muted-foreground">{tx("还没有录像", "No recordings yet")}</li> : items.map((item) => (
              <li key={item.id} className={`flex flex-wrap items-center gap-2 px-3 py-1.5 ${playing?.id === item.id ? "bg-accent" : ""}`}>
                <span className="min-w-0 flex-1 truncate">{item.hostName} · {item.username}</span>
                <span className="text-xs text-muted-foreground">{formatTimestamp(item.startedAt)}{item.endedAt ? ` · ${Math.max(1, Math.round((Date.parse(item.endedAt) - Date.parse(item.startedAt)) / 60000))} min` : ` · ${tx("进行中", "live")}`}{item.truncated ? ` · ${tx("超过 20 MB 已截断", "cut at 20 MB")}` : ""}</span>
                <Button size="sm" variant="outline" onClick={() => setPlaying(item)}><Play className="h-3.5 w-3.5" />{tx("播放", "Play")}</Button>
                <Button size="sm" variant="ghost" aria-label={tx("删除", "Delete")} onClick={() => void remove(item)}><Trash2 className="h-3.5 w-3.5" /></Button>
              </li>
            ))}
          </ul>
        </div>
      </DialogContent>
    </Dialog>
  );
}

type CastEvent = [number, string, string];

function CastPlayer({ recording }: { recording: Recording }) {
  const { tx } = useI18n();
  const container = useRef<HTMLDivElement>(null);
  const terminal = useRef<XTerm | null>(null);
  const events = useRef<CastEvent[]>([]);
  const position = useRef(0);
  const clock = useRef(0);
  const size = useRef({ cols: 120, rows: 32 });
  const [paused, setPaused] = useState(false);
  const [speed, setSpeed] = useState(2);
  const [progress, setProgress] = useState(0);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    const term = new XTerm({ fontSize: 13, convertEol: false, cols: 120, rows: 28, disableStdin: true, theme: { background: "#0b1220" } });
    terminal.current = term;
    if (container.current) term.open(container.current);
    fetch(appPath(`/api/v8/terminal/recordings/${recording.id}/cast`), { credentials: "include" })
      .then((response) => response.text())
      .then((text) => {
        const lines = text.split("\n").filter(Boolean);
        try {
          const header = JSON.parse(lines[0] || "{}") as { width?: number; height?: number };
          if (header.width && header.height) size.current = { cols: header.width, rows: header.height };
        } catch { /* keep the default size */ }
        term.resize(size.current.cols, size.current.rows);
        // "o" is output, "r" a terminal size change ("COLSxROWS").
        events.current = lines.slice(1).map((line) => { try { return JSON.parse(line) as CastEvent; } catch { return null; } }).filter((event): event is CastEvent => Array.isArray(event) && (event[1] === "o" || event[1] === "r"));
        setLoading(false);
      })
      .catch(() => setLoading(false));
    return () => term.dispose();
  }, [recording.id]);

  useEffect(() => {
    if (loading || paused) return;
    const step = 50;
    const timer = window.setInterval(() => {
      clock.current += (step / 1000) * speed;
      const list = events.current;
      // Long idle gaps are skipped down to a second.
      if (position.current < list.length && list[position.current][0] - clock.current > 1) clock.current = list[position.current][0] - 1;
      while (position.current < list.length && list[position.current][0] <= clock.current) {
        const [, kind, data] = list[position.current];
        if (kind === "r") {
          const [cols, rows] = data.split("x").map(Number);
          if (cols > 1 && rows > 1) terminal.current?.resize(cols, rows);
        } else {
          terminal.current?.write(data);
        }
        position.current += 1;
      }
      setProgress(list.length ? position.current / list.length : 1);
      if (position.current >= list.length) setPaused(true);
    }, step);
    return () => window.clearInterval(timer);
  }, [loading, paused, speed]);

  function restart() {
    terminal.current?.reset();
    terminal.current?.resize(size.current.cols, size.current.rows);
    position.current = 0;
    clock.current = 0;
    setProgress(0);
    setPaused(false);
  }

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span className="min-w-0 flex-1 truncate font-medium">{recording.hostName} · {recording.username} · {formatTimestamp(recording.startedAt)}</span>
        <Button size="sm" variant="outline" disabled={loading} onClick={() => (progress >= 1 ? restart() : setPaused((value) => !value))}>{paused || progress >= 1 ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}{progress >= 1 ? tx("重播", "Replay") : paused ? tx("继续", "Resume") : tx("暂停", "Pause")}</Button>
        <select className="h-8 rounded-md border bg-background px-2 text-sm" value={speed} onChange={(event) => setSpeed(Number(event.target.value))} aria-label={tx("速度", "Speed")}><option value={1}>1×</option><option value={2}>2×</option><option value={4}>4×</option><option value={8}>8×</option></select>
        <span className="text-xs tabular-nums text-muted-foreground">{Math.round(progress * 100)}%</span>
      </div>
      <div ref={container} className="overflow-x-auto rounded-md border bg-[#0b1220] p-1" />
      {loading && <p className="text-xs text-muted-foreground">{tx("正在读取录像…", "Loading the recording…")}</p>}
    </div>
  );
}
