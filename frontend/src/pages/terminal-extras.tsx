import { useEffect, useRef, useState } from "react";
import { Loader2, Pause, Play, Trash2 } from "lucide-react";
import { Terminal as XTerm } from "@xterm/xterm";
import { appPath } from "@/app/routes";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";

type HostRow = { id: string; name?: string; address?: string; enabled?: boolean; os?: string };
type BatchResult = { hostId: string; hostName: string; state: "queued" | "running" | "success" | "failed" | "cancelled"; exitCode: number; output?: string; error?: string; durationMs: number };
type Batch = { id: string; command: string; root?: boolean; done: boolean; cancelled?: boolean; results: BatchResult[] };

/** BatchExecDialog: one command on several hosts, eight at a time. */
export function BatchExecDialog({ open, onOpenChange, hosts, initialHostId }: { open: boolean; onOpenChange: (open: boolean) => void; hosts: HostRow[]; initialHostId?: string }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [selected, setSelected] = useState<string[]>(initialHostId ? [initialHostId] : []);
  const [command, setCommand] = useState("");
  const [timeout, setTimeoutSeconds] = useState(120);
  const [approved, setApproved] = useState(false);
  const [asRoot, setAsRoot] = useState(false);
  const [batch, setBatch] = useState<Batch | null>(null);
  const [expanded, setExpanded] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const usable = hosts.filter((host) => host.enabled !== false);

  useEffect(() => {
    if (!batch || batch.done) return;
    const timer = window.setInterval(() => {
      v8Api.call<{ batch: Batch }>("GET", `/api/v8/batch-exec/${batch.id}`).then((response) => setBatch(response.batch)).catch(() => undefined);
    }, 1000);
    return () => window.clearInterval(timer);
  }, [batch]);

  async function run() {
    setBusy(true);
    try {
      const response = await v8Api.call<{ batch: Batch }>("POST", "/api/v8/batch-exec", { hostIds: selected, command: command.trim(), timeoutSeconds: timeout, asRoot, confirm: true });
      setBatch(response.batch);
      setApproved(false);
    } catch (failure) {
      toast(tx("执行失败", "Run failed"), errorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  }

  async function stop() {
    if (!batch) return;
    try {
      await v8Api.cancelTask(batch.id);
    } catch (failure) {
      toast(tx("取消失败", "Cancel failed"), errorMessage(failure, t));
    }
  }

  const finished = batch?.results.filter((item) => item.state === "success" || item.state === "failed").length || 0;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{tx("在多台主机上执行", "Run on several hosts")}</DialogTitle>
          <DialogDescription>{tx("同一条命令在所选主机上并行执行（每次 8 台），逐台显示输出和退出码；每台的执行都写入审计。每次执行也是任务中心里的一个任务，可在那里查看和取消；完整输出在本页保留 1 小时。", "The same command runs on the chosen hosts in parallel (eight at a time), with each host's output and exit code; every run is audited. Each run is also a task in the Task Center, where it can be followed and cancelled; the full output stays here for an hour.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div className="max-h-40 overflow-y-auto rounded-md border p-2">
            <label className="mb-1 flex items-center gap-2 text-xs font-medium"><input type="checkbox" checked={selected.length === usable.length && usable.length > 0} onChange={(event) => setSelected(event.target.checked ? usable.map((host) => host.id) : [])} />{tx("全选", "All")} ({selected.length}/{usable.length})</label>
            <div className="grid gap-1 sm:grid-cols-2">
              {usable.map((host) => (
                <label key={host.id} className="flex min-w-0 items-center gap-2 text-sm">
                  <input type="checkbox" checked={selected.includes(host.id)} onChange={(event) => setSelected((current) => event.target.checked ? [...current, host.id] : current.filter((id) => id !== host.id))} />
                  <span className="truncate">{host.name || host.address || host.id}</span>
                  {/windows/i.test(host.os || "") && <Badge variant="secondary" className="h-4 text-[10px]">PowerShell</Badge>}
                </label>
              ))}
            </div>
          </div>
          <textarea className="min-h-20 w-full rounded-md border bg-background p-2 font-mono text-sm" value={command} maxLength={8000} onChange={(event) => setCommand(event.target.value)} placeholder={tx("例如：df -h /  （Windows 主机用 PowerShell 语法）", "e.g. df -h /  (PowerShell syntax on Windows hosts)")} />
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2 text-sm">{tx("单台超时", "Timeout per host")}<select className="h-8 rounded-md border bg-background px-2 text-sm" value={timeout} onChange={(event) => setTimeoutSeconds(Number(event.target.value))}><option value={30}>30s</option><option value={120}>2 min</option><option value={600}>10 min</option><option value={1800}>30 min</option></select></label>
            <label className="flex items-center gap-2 text-sm" title={tx("专用 Agent 平时以普通用户执行命令；勾选后经 root 通道执行，每台主机的执行都记入审计", "Dedicated Agents run commands as their own user; this runs them as root, and every host's run is audited")}><input type="checkbox" checked={asRoot} onChange={(event) => { setAsRoot(event.target.checked); setApproved(false); }} />{tx("以 root 运行", "Run as root")}</label>
            <label className={`flex items-center gap-2 text-sm ${asRoot ? "text-amber-600 dark:text-amber-400" : ""}`}><input type="checkbox" checked={approved} onChange={(event) => setApproved(event.target.checked)} />{asRoot ? tx("我确认以 root 身份在 {n} 台主机上执行这条命令", "I confirm running this command as root on {n} hosts", { n: selected.length }) : tx("我确认在 {n} 台主机上执行这条命令", "I confirm running this command on {n} hosts", { n: selected.length })}</label>
            <Button className="ml-auto" disabled={busy || !approved || !selected.length || !command.trim() || (batch !== null && !batch.done)} onClick={() => void run()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{tx("执行", "Run")}</Button>
          </div>
          {batch && (
            <div className="space-y-1.5">
              <div className="flex flex-wrap items-center gap-2">
                <p className="min-w-0 flex-1 text-xs text-muted-foreground">{batch.done ? (batch.cancelled ? tx("已取消：成功 {ok}，失败 {bad}", "Cancelled: {ok} succeeded, {bad} failed", { ok: batch.results.filter((item) => item.state === "success").length, bad: batch.results.filter((item) => item.state === "failed").length }) : tx("完成：成功 {ok}，失败 {bad}", "Done: {ok} succeeded, {bad} failed", { ok: batch.results.filter((item) => item.state === "success").length, bad: batch.results.filter((item) => item.state === "failed").length })) : tx("执行中 {n}/{total}", "Running {n}/{total}", { n: finished, total: batch.results.length })}</p>
                {!batch.done && <Button size="sm" variant="outline" onClick={() => void stop()}>{tx("取消", "Cancel")}</Button>}
                <a className="text-xs text-primary hover:underline" href={appPath("/tasks")}>{tx("在任务中心查看", "Open in Task Center")}</a>
              </div>
              <ul className="max-h-80 divide-y overflow-y-auto rounded-md border text-sm">
                {batch.results.map((item) => (
                  <li key={item.hostId}>
                    <button type="button" className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-muted" onClick={() => setExpanded(expanded === item.hostId ? "" : item.hostId)}>
                      {item.state === "running" || item.state === "queued" ? <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" /> : <span className={`h-2 w-2 rounded-full ${item.state === "success" ? "bg-emerald-500" : item.state === "cancelled" ? "bg-muted-foreground" : "bg-destructive"}`} />}
                      <span className="min-w-0 flex-1 truncate">{item.hostName}</span>
                      {(item.state === "success" || item.state === "failed") && <span className="text-xs text-muted-foreground">exit {item.exitCode} · {(item.durationMs / 1000).toFixed(1)}s</span>}
                      {item.state === "cancelled" && <span className="text-xs text-muted-foreground">{tx("已取消", "Cancelled")}</span>}
                    </button>
                    {expanded === item.hostId && <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all bg-muted/40 px-3 py-2 font-mono text-xs">{item.error ? `${item.error}\n` : ""}{item.output || tx("（无输出）", "(no output)")}</pre>}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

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
