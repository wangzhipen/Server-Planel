import { useEffect, useMemo, useRef, useState } from "react";
import { Download, Pause, Play, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import type { K8sCluster } from "./k8s-format";

const MAX_LINES = 5000;
const control = "h-8 rounded-md border bg-background px-2 text-xs outline-none focus:ring-2 focus:ring-ring";

export function logsURL(clusterId: string, params: Record<string, string>) {
  return `/api/v8/k8s/clusters/${encodeURIComponent(clusterId)}/logs?${new URLSearchParams(params)}`;
}

/** Live container logs: follow, previous crash, filter, download. */
export function K8sLogs({ cluster, namespace, pod, containers, initialContainer, initialPrevious = false }: {
  cluster: K8sCluster; namespace: string; pod: string; containers: string[]; initialContainer?: string; initialPrevious?: boolean;
}) {
  const [container, setContainer] = useState(initialContainer || containers[0] || "");
  const [previous, setPrevious] = useState(initialPrevious);
  const [follow, setFollow] = useState(!initialPrevious);
  const [timestamps, setTimestamps] = useState(false);
  const [tail, setTail] = useState("500");
  const [filter, setFilter] = useState("");
  const [lines, setLines] = useState<string[]>([]);
  const [state, setState] = useState<{ status: "loading" | "live" | "ended" | "error"; skipped: number; message?: string }>({ status: "loading", skipped: 0 });
  const [paused, setPaused] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const pausedRef = useRef(false);
  pausedRef.current = paused;
  const buffer = useRef<string[]>([]);
  useEffect(() => {
    setLines([]);
    buffer.current = [];
    setState({ status: "loading", skipped: 0 });
    const params: Record<string, string> = { namespace, pod, container, tail };
    if (previous) params.previous = "1";
    if (follow && !previous) params.follow = "1";
    if (timestamps) params.timestamps = "1";
    const source = new EventSource(logsURL(cluster.id, params), { withCredentials: true });
    source.onopen = () => setState((s) => (s.status === "loading" ? { ...s, status: "live" } : s));
    source.onmessage = (message) => {
      let event: { lines?: string[]; skipped?: number; end?: boolean };
      try { event = JSON.parse(message.data); } catch { return; }
      if (event.end) { setState((s) => ({ ...s, status: "ended" })); source.close(); return; }
      setState((s) => ({ status: "live", skipped: s.skipped + (event.skipped || 0) }));
      if (event.lines?.length) {
        buffer.current = [...buffer.current, ...event.lines].slice(-MAX_LINES);
        if (!pausedRef.current) setLines(buffer.current);
      }
    };
    source.onerror = () => {
      // A refused request (no permission, no previous container) closes
      // the source; a dropped connection retries by itself.
      if (source.readyState === EventSource.CLOSED) setState((s) => ({ ...s, status: s.status === "live" ? "ended" : "error", message: s.status === "live" ? undefined : localize("无法读取日志（容器还没启动、没有上次崩溃的日志，或你没有权限）", "Cannot read the log (not started, no previous run, or no permission)") }));
    };
    return () => source.close();
  }, [cluster.id, namespace, pod, container, previous, follow, timestamps, tail]);
  useEffect(() => { if (!paused) setLines(buffer.current); }, [paused]);
  useEffect(() => {
    const element = box.current;
    if (element && pinned.current) element.scrollTop = element.scrollHeight;
  }, [lines]);
  const shown = useMemo(() => {
    const text = filter.trim().toLowerCase();
    return text ? lines.filter((line) => line.toLowerCase().includes(text)) : lines;
  }, [lines, filter]);
  const download = logsURL(cluster.id, { namespace, pod, container, download: "1", ...(previous ? { previous: "1" } : {}) });
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        {containers.length > 1 && (
          <select className={control} value={container} onChange={(event) => setContainer(event.target.value)} aria-label={localize("容器", "Container")}>
            {containers.map((name) => <option key={name} value={name}>{name}</option>)}
          </select>
        )}
        <select className={control} value={tail} onChange={(event) => setTail(event.target.value)} aria-label={localize("行数", "Lines")}>
          {["100", "500", "2000", "10000"].map((value) => <option key={value} value={value}>{localize("最近 {n} 行", "last {n}", { n: value })}</option>)}
        </select>
        <label className="flex items-center gap-1"><input type="checkbox" checked={previous} onChange={(event) => setPrevious(event.target.checked)} />{localize("上次崩溃时", "Previous run")}</label>
        <label className="flex items-center gap-1"><input type="checkbox" checked={follow && !previous} disabled={previous} onChange={(event) => setFollow(event.target.checked)} />{localize("实时跟随", "Follow")}</label>
        <label className="flex items-center gap-1"><input type="checkbox" checked={timestamps} onChange={(event) => setTimestamps(event.target.checked)} />{localize("时间", "Timestamps")}</label>
        <input className={cn(control, "min-w-[8rem] flex-1")} value={filter} onChange={(event) => setFilter(event.target.value)} placeholder={localize("过滤关键词", "Filter")} />
        <Button size="sm" variant="ghost" onClick={() => setPaused(!paused)} aria-label={paused ? localize("继续", "Resume") : localize("暂停", "Pause")}>{paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}</Button>
        <Button size="sm" variant="ghost" onClick={() => { buffer.current = []; setLines([]); }} aria-label={localize("清屏", "Clear")}><Trash2 className="h-4 w-4" /></Button>
        <a href={download} className="inline-flex h-8 items-center gap-1 rounded-md px-2 hover:bg-muted" download><Download className="h-4 w-4" />{localize("下载", "Download")}</a>
      </div>
      <div ref={box} onScroll={(event) => { const el = event.currentTarget; pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40; }}
        className="h-[55vh] overflow-auto rounded-lg bg-[#0d1117] p-3 font-mono text-[11.5px] leading-5 text-[#c9d1d9]">
        {shown.map((line, index) => <div key={index} className="whitespace-pre-wrap break-all">{line || " "}</div>)}
        {state.status === "loading" && <p className="text-[#8b949e]">{localize("正在连接…", "Connecting…")}</p>}
        {state.status === "live" && shown.length === 0 && <p className="text-[#8b949e]">{follow && !previous ? localize("已连接，容器暂时没有输出日志，有新内容会自动显示。", "Connected; the container has not logged anything yet. New lines appear here.") : localize("没有日志", "No log lines")}</p>}
        {state.status === "error" && <p className="text-[#f85149]">{state.message}</p>}
        {state.status === "ended" && <p className="text-[#8b949e]">{localize("—— 日志结束 ——", "— end of log —")}</p>}
      </div>
      <p className="text-xs text-muted-foreground">
        {paused ? localize("已暂停显示（仍在接收）", "Display paused (still receiving)") : ""}
        {state.skipped > 0 ? localize(" 输出太快，已跳过 {n} 行以免占满连接；可以下载完整日志。", " Output too fast: {n} lines skipped; download the full log.", { n: state.skipped }) : ""}
        {lines.length >= MAX_LINES ? localize(" 只保留最近 {n} 行。", " Keeping the last {n} lines.", { n: MAX_LINES }) : ""}
      </p>
    </div>
  );
}
