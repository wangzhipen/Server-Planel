import { LoadingState } from "@/components/ui/states";
import { useEffect, useRef, useState } from "react";
import { Loader2, Pause, Play, Search, Trash2 } from "lucide-react";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { loadTerminalPrefs, terminalThemes } from "@/lib/terminal-prefs";
import { errorMessage } from "@/errors";
import "@/i18n/pages/terminal-recording";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";

import { RecordingAuditEvents } from "@/pages/recording-audit-events";

export { BatchExecDialog } from "@/pages/batch-exec-dialog";

type Recording = { id: string; username: string; hostId: string; hostName: string; startedAt: string; endedAt?: string; bytes: number; truncated?: boolean };

/** RecordingsDialog: recorded terminal sessions (output only), played back with their timing. */
export function RecordingsDialog({ open, onOpenChange, hostId }: { open: boolean; onOpenChange: (open: boolean) => void; hostId?: string }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [items, setItems] = useState<Recording[] | null>(null);
  // null until the setting has loaded, so the box never shows a guess.
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [allHosts, setAllHosts] = useState(false);
  const [playing, setPlaying] = useState<{ recording: Recording; at?: number } | null>(null);
  const [query, setQuery] = useState("");
  const [matches, setMatches] = useState<Array<{ recording: Recording; at: number; line: string }> | null>(null);
  const [searching, setSearching] = useState(false);
  async function search() {
    const text = query.trim();
    if (text.length < 2) {
      setMatches(null);
      return;
    }
    setSearching(true);
    try {
      const params = new URLSearchParams({ q: text });
      if (!allHosts && hostId) params.set("hostId", hostId);
      const response = await v8Api.call<{ matches: Array<{ recording: Recording; at: number; line: string }> }>("GET", `/api/v8/terminal/recordings/search?${params.toString()}`);
      setMatches(response.matches || []);
    } catch (failure) {
      toast(tx("搜索失败", "Search failed"), errorMessage(failure, t));
    } finally {
      setSearching(false);
    }
  }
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
    if (!(await confirm(tx("{host} 上 {user} 在 {time} 的这段录像会被永久删除。", "The recording of {user} on {host} at {time} is deleted for good.", { host: item.hostName, user: item.username, time: formatTimestamp(item.startedAt) }), { title: tx("删除这段录像？", "Delete this recording?"), confirmLabel: tx("删除", "Delete"), destructive: true }))) return;
    try {
      await v8Api.call("DELETE", `/api/v8/terminal/recordings/${item.id}`);
      if (playing?.recording.id === item.id) setPlaying(null);
      setMatches((current) => current?.filter((match) => match.recording.id !== item.id) ?? null);
      load();
    } catch (failure) {
      toast(tx("删除失败", "Delete failed"), errorMessage(failure, t));
    }
  }
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {confirmDialog}
      <DialogContent className="max-w-4xl">
        <DialogHeader>
          <DialogTitle>{tx("终端录像", "Terminal recordings")}</DialogTitle>
          <DialogDescription>{tx("记录网页终端里主机输出的内容和时间（不记录键盘输入，密码不会被录下），保留 30 天。", "What hosts printed in the web terminal, with timing (keystrokes are not recorded, so passwords stay out); kept for 30 days.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-4 text-sm">
            <label className="flex items-center gap-2"><Checkbox checked={enabled === true} disabled={enabled === null} onChange={(event) => void toggle(event.target.checked)} />{tx("录制新的终端会话", "Record new terminal sessions")}</label>
            {hostId && <label className="flex items-center gap-2"><Checkbox checked={allHosts} onChange={(event) => setAllHosts(event.target.checked)} />{tx("显示所有主机", "All hosts")}</label>}
          </div>
          <form className="flex items-center gap-2" onSubmit={(event) => { event.preventDefault(); void search(); }}>
            <Input className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-sm" value={query} maxLength={200} onChange={(event) => { setQuery(event.target.value); if (!event.target.value.trim()) setMatches(null); }} placeholder={tx("按命令或输出内容搜索，如 rm -rf、systemctl restart", "Search commands or output, e.g. rm -rf, systemctl restart")} />
            <Button size="sm" type="submit" variant="outline" disabled={searching || query.trim().length < 2}>{searching ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Search className="h-3.5 w-3.5" />}{tx("搜索", "Search")}</Button>
          </form>
          {playing && <CastPlayer key={`${playing.recording.id}:${playing.at ?? 0}`} recording={playing.recording} startAt={playing.at} />}
          {playing && <RecordingAuditEvents hostId={playing.recording.hostId} from={playing.recording.startedAt} to={playing.recording.endedAt} />}
          {matches && (
            <ul className="max-h-56 divide-y overflow-y-auto rounded-md border text-sm">
              {!matches.length ? <li className="p-3 text-center text-muted-foreground">{tx("没有找到", "No matches")}</li> : matches.map((match, index) => (
                <li key={`${match.recording.id}-${index}`} className="flex flex-wrap items-center gap-2 px-3 py-1.5">
                  <code className="min-w-0 flex-1 truncate font-mono text-xs" title={match.line}>{match.line}</code>
                  <span className="text-xs text-muted-foreground">{match.recording.hostName} · {match.recording.username} · {formatTimestamp(new Date(Date.parse(match.recording.startedAt) + match.at * 1000).toISOString())}</span>
                  <Button size="sm" variant="outline" onClick={() => setPlaying({ recording: match.recording, at: match.at })}><Play className="h-3.5 w-3.5" />{tx("从这里播放", "Play from here")}</Button>
                </li>
              ))}
            </ul>
          )}
          <ul className="max-h-72 divide-y overflow-y-auto rounded-md border text-sm">
            {items === null ? <li className="p-4"><LoadingState className="py-4" /></li> : !items.length ? <li className="p-4 text-center text-muted-foreground">{tx("还没有录像", "No recordings yet")}</li> : items.map((item) => (
              <li key={item.id} className={`flex flex-wrap items-center gap-2 px-3 py-1.5 ${playing?.recording.id === item.id ? "bg-accent" : ""}`}>
                <span className="min-w-0 flex-1 truncate">{item.hostName} · {item.username}</span>
                <span className="text-xs text-muted-foreground">{formatTimestamp(item.startedAt)}{item.endedAt ? ` · ${Math.max(1, Math.round((Date.parse(item.endedAt) - Date.parse(item.startedAt)) / 60000))} min` : ` · ${tx("进行中", "live")}`}{item.truncated ? ` · ${tx("超过 20 MB 已截断", "cut at 20 MB")}` : ""}</span>
                <Button size="sm" variant="outline" onClick={() => setPlaying({ recording: item })}><Play className="h-3.5 w-3.5" />{tx("播放", "Play")}</Button>
                <Button size="sm" variant="ghost" aria-label={tx("删除", "Delete")} onClick={() => void remove(item)}><Trash2 className="h-3.5 w-3.5" /></Button>
              </li>
            ))}
          </ul>
        </div>
      </DialogContent>
    </Dialog>
  );
}

/** RecordingPlayer plays one terminal recording, optionally from a second in (audit timeline links). */
export function RecordingPlayer({ recordingId, startAt }: { recordingId: string; startAt?: number }) {
  return <CastPlayer recording={{ id: recordingId, username: "", hostId: "", hostName: "", startedAt: "", bytes: 0 }} startAt={startAt} />;
}

type CastEvent = [number, string, string];

function CastPlayer({ recording, startAt }: { recording: Recording; startAt?: number }) {
  const { tx, t } = useI18n();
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
  const [failed, setFailed] = useState(false);
  const [palette] = useState(() => terminalThemes[loadTerminalPrefs().theme] ?? terminalThemes.stone);

  useEffect(() => {
    const term = new XTerm({ fontSize: 13, convertEol: false, cols: 120, rows: 28, disableStdin: true, theme: palette.theme });
    terminal.current = term;
    position.current = 0;
    clock.current = 0;
    let disposed = false;
    if (container.current) term.open(container.current);
    // API routes live at /api, not under the /app page prefix.
    fetch(`/api/v8/terminal/recordings/${encodeURIComponent(recording.id)}/cast`, { credentials: "include" })
      .then((response) => { if (!response.ok) throw new Error(String(response.status)); return response; })
      .then((response) => response.text())
      .then((text) => {
        if (disposed) return;
        const lines = text.split("\n").filter(Boolean);
        try {
          const header = JSON.parse(lines[0] || "{}") as { width?: number; height?: number };
          if (header.width && header.height) size.current = { cols: header.width, rows: header.height };
        } catch { /* keep the default size */ }
        term.resize(size.current.cols, size.current.rows);
        // "o" is output, "r" a terminal size change ("COLSxROWS").
        events.current = lines.slice(1).map((line) => { try { return JSON.parse(line) as CastEvent; } catch { return null; } }).filter((event): event is CastEvent => Array.isArray(event) && (event[1] === "o" || event[1] === "r"));
        // From a search match: draw everything up to a few seconds before it at once.
        if (startAt && startAt > 3) {
          const until = startAt - 3;
          const list = events.current;
          while (position.current < list.length && list[position.current][0] <= until) {
            const [, kind, data] = list[position.current];
            if (kind === "r") {
              const [cols, rows] = data.split("x").map(Number);
              if (cols > 1 && rows > 1) term.resize(cols, rows);
            } else {
              term.write(data);
            }
            position.current += 1;
          }
          clock.current = until;
        }
        setLoading(false);
      })
      .catch(() => { setFailed(true); setLoading(false); });
    return () => { disposed = true; term.dispose(); };
    // startAt only matters for the first load of this recording.
    // eslint-disable-next-line react-hooks/exhaustive-deps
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
        <span className="min-w-0 flex-1 truncate font-medium">{recording.startedAt ? [recording.hostName, recording.username, formatTimestamp(recording.startedAt)].filter(Boolean).join(" · ") : ""}</span>
        <Button size="sm" variant="outline" disabled={loading} onClick={() => (progress >= 1 ? restart() : setPaused((value) => !value))}>{paused || progress >= 1 ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}{progress >= 1 ? tx("重播", "Replay") : paused ? tx("继续", "Resume") : tx("暂停", "Pause")}</Button>
        <Select className="w-auto h-8 rounded-md border bg-background px-2 text-sm" value={speed} onChange={(event) => setSpeed(Number(event.target.value))} aria-label={tx("速度", "Speed")}><option value={1}>1×</option><option value={2}>2×</option><option value={4}>4×</option><option value={8}>8×</option></Select>
        <span className="text-xs tabular-nums text-muted-foreground">{Math.round(progress * 100)}%</span>
      </div>
      <div ref={container} className="overflow-x-auto rounded-md border p-1" style={{ background: palette.background }} />
      {loading && <p className="text-xs text-muted-foreground">{tx("正在读取录像…", "Loading the recording…")}</p>}
      {failed && <p className="text-xs text-destructive">{t("terminalRecording.loadFailed")}</p>}
    </div>
  );
}
