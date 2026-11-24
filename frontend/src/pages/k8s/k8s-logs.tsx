import { useEffect, useMemo, useRef, useState } from "react";
import { Download, History, Pause, Play, Trash2 } from "lucide-react";

import { appPath } from "@/app/routes";
import { Button } from "@/components/ui/button";
import { localize, useI18n, listSep } from "@/i18n";
import "@/i18n/pages/k8s-history";
import { openAppPath } from "@/lib/app-navigate";
import { cn } from "@/lib/utils";
import type { K8sCluster } from "./k8s-format";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { VirtualList } from "@/components/ui/virtual-list";

const MAX_LINES = 5000;
const control = "h-8 rounded-md border bg-background px-2 text-xs outline-none focus:ring-2 focus:ring-ring";

export function logsURL(clusterId: string, params: Record<string, string>) {
  return `/api/v8/k8s/clusters/${encodeURIComponent(clusterId)}/logs?${new URLSearchParams(params)}`;
}

/** Live container logs: follow, previous crash, filter, download. */
export function K8sLogs({ cluster, namespace, pod, containers, initialContainer, initialPrevious = false }: {
  cluster: K8sCluster; namespace: string; pod: string; containers: string[]; initialContainer?: string; initialPrevious?: boolean;
}) {
  const { t } = useI18n();
  const [container, setContainer] = useState(initialContainer || containers[0] || "");
  const [previous, setPrevious] = useState(initialPrevious);
  const [follow, setFollow] = useState(!initialPrevious);
  const [timestamps, setTimestamps] = useState(false);
  const [tail, setTail] = useState("500");
  const [filter, setFilter] = useState("");
  const [lines, setLines] = useState<string[]>([]);
  const [state, setState] = useState<{ status: "loading" | "live" | "ended" | "error"; skipped: number; message?: string }>({ status: "loading", skipped: 0 });
  const [paused, setPaused] = useState(false);
  const pausedRef = useRef(false);
  pausedRef.current = paused;
  const buffer = useRef<string[]>([]);
  const flushRaf = useRef<number | null>(null);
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
        if (!pausedRef.current && flushRaf.current === null) {
          flushRaf.current = window.requestAnimationFrame(() => {
            flushRaf.current = null;
            if (!pausedRef.current) setLines(buffer.current);
          });
        }
      }
    };
    source.onerror = () => {
      // A refused request (no permission, no previous container) closes
      // the source; a dropped connection retries by itself.
      if (source.readyState === EventSource.CLOSED) setState((s) => ({ ...s, status: s.status === "live" ? "ended" : "error", message: s.status === "live" ? undefined : localize("无法读取日志（容器还没启动、没有上次崩溃的日志，或你没有权限）", "Cannot read the log (not started, no previous run, or no permission)") }));
    };
    return () => {
      source.close();
      if (flushRaf.current !== null) {
        window.cancelAnimationFrame(flushRaf.current);
        flushRaf.current = null;
      }
    };
  }, [cluster.id, namespace, pod, container, previous, follow, timestamps, tail]);
  useEffect(() => { if (!paused) setLines(buffer.current); }, [paused]);
  const shown = useMemo(() => {
    const text = filter.trim().toLowerCase();
    return text ? lines.filter((line) => line.toLowerCase().includes(text)) : lines;
  }, [lines, filter]);
  const download = logsURL(cluster.id, { namespace, pod, container, download: "1", ...(previous ? { previous: "1" } : {}) });
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        {containers.length > 1 && (
          <Select className={`w-auto ${control}`} value={container} onChange={(event) => setContainer(event.target.value)} aria-label={localize("容器", "Container")}>
            {containers.map((name) => <option key={name} value={name}>{name}</option>)}
          </Select>
        )}
        <Select className={`w-auto ${control}`} value={tail} onChange={(event) => setTail(event.target.value)} aria-label={localize("行数", "Lines")}>
          {["100", "500", "2000", "10000"].map((value) => <option key={value} value={value}>{localize("最近 {n} 行", "last {n}", { n: value })}</option>)}
        </Select>
        <label className="flex items-center gap-1"><Checkbox checked={previous} onChange={(event) => setPrevious(event.target.checked)} />{localize("上次崩溃时", "Previous run")}</label>
        <label className="flex items-center gap-1"><Checkbox checked={follow && !previous} disabled={previous} onChange={(event) => setFollow(event.target.checked)} />{localize("实时跟随", "Follow")}</label>
        <label className="flex items-center gap-1"><Checkbox checked={timestamps} onChange={(event) => setTimestamps(event.target.checked)} />{localize("时间", "Timestamps")}</label>
        <Input className={cn(control, "min-w-[8rem] flex-1")} value={filter} onChange={(event) => setFilter(event.target.value)} placeholder={localize("过滤关键词", "Filter")} />
        <Button size="sm" variant="ghost" onClick={() => setPaused(!paused)} aria-label={paused ? localize("继续", "Resume") : localize("暂停", "Pause")}>{paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}</Button>
        <Button size="sm" variant="ghost" onClick={() => { buffer.current = []; setLines([]); }} aria-label={localize("清屏", "Clear")}><Trash2 className="h-4 w-4" /></Button>
        <a href={download} className="inline-flex h-8 items-center gap-1 rounded-md px-2 hover:bg-muted" download><Download className="h-4 w-4" />{localize("下载", "Download")}</a>
        <Button size="sm" variant="ghost" title={t("k8sHistory.podLogsHint")} onClick={() => openAppPath(appPath(storedLogsPath(namespace, pod, container)))}><History className="h-4 w-4" />{t("k8sHistory.podLogs")}</Button>
      </div>
      <VirtualList
        items={shown}
        itemHeight={20}
        followBottom
        className="h-[55vh] overflow-auto rounded-lg bg-code p-3 font-mono text-micro leading-5 text-code-foreground"
        renderItem={(line, index) => <div key={index} className="whitespace-pre-wrap break-all">{line || " "}</div>}
        footer={
          <>
            {state.status === "loading" && <p className="text-code-muted">{localize("正在连接…", "Connecting…")}</p>}
            {state.status === "live" && shown.length === 0 && <p className="text-code-muted">{follow && !previous ? localize("已连接，容器暂时没有输出日志，有新内容会自动显示。", "Connected; the container has not logged anything yet. New lines appear here.") : localize("没有日志", "No log lines")}</p>}
            {state.status === "error" && <p className="text-code-error">{state.message}</p>}
            {state.status === "ended" && <p className="text-code-muted">{localize("—— 日志结束 ——", "— end of log —")}</p>}
          </>
        }
      />
      <p className="text-xs text-muted-foreground">
        {paused ? localize("已暂停显示（仍在接收）", "Display paused (still receiving)") : ""}
        {state.skipped > 0 ? localize(" 输出太快，已跳过 {n} 行以免占满连接；可以下载完整日志。", " Output too fast: {n} lines skipped; download the full log.", { n: state.skipped }) : ""}
        {lines.length >= MAX_LINES ? localize(" 只保留最近 {n} 行。", " Keeping the last {n} lines.", { n: MAX_LINES }) : ""}
      </p>
    </div>
  );
}

/** storedLogsPath opens the operational log search on a Pod's lines the node
 * Agents kept (log audit LA6): any time range, also after the Pod is gone. */
export function storedLogsPath(namespace: string, pod: string, container: string) {
  const params = new URLSearchParams({ view: "logs", source: `pod:${namespace}`, q: container ? `${pod}/${container}:` : `${pod}/` });
  return `/audit?${params.toString()}`;
}

export type MergedLine = { pod: string; at: number; time: string; text: string };

/** Splits a "--timestamps" line into its time and text. */
export function splitTimestamp(line: string): { at: number; time: string; text: string } {
  const match = /^(\d{4}-\d\d-\d\dT[\d:.]+(?:Z|[+-]\d\d:\d\d))\s(.*)$/.exec(line);
  if (!match) return { at: NaN, time: "", text: line };
  return { at: Date.parse(match[1]), time: match[1], text: match[2] };
}

/**
 * Every pod's lines in one timeline. Lines without a time keep their place
 * after the line before them in the same pod; equal times keep pod order.
 */
export function mergePodLogs(perPod: Array<[string, string[]]>): MergedLine[] {
  const all: Array<MergedLine & { order: number }> = [];
  let order = 0;
  for (const [pod, lines] of perPod) {
    let last = -Infinity;
    for (const line of lines) {
      const parsed = splitTimestamp(line);
      const at = Number.isFinite(parsed.at) ? parsed.at : last;
      last = at;
      all.push({ pod, at, time: parsed.time, text: parsed.text, order: order++ });
    }
  }
  return all.sort((a, b) => (a.at === b.at ? 0 : a.at - b.at) || a.order - b.order).map(({ order: _order, ...line }) => line);
}

/** Reads one pod's recent lines without following, resolving when the stream ends. */
function readPodLog(clusterId: string, params: Record<string, string>, signal: AbortSignal): Promise<string[]> {
  return new Promise((resolve, reject) => {
    const lines: string[] = [];
    const source = new EventSource(logsURL(clusterId, { ...params, timestamps: "1" }), { withCredentials: true });
    const abort = () => finish(new Error("aborted"));
    const timer = window.setTimeout(() => finish(), 20_000);
    function finish(error?: Error) {
      source.close();
      window.clearTimeout(timer);
      signal.removeEventListener("abort", abort);
      if (error) reject(error);
      else resolve(lines);
    }
    signal.addEventListener("abort", abort);
    source.onmessage = (message) => {
      let event: { lines?: string[]; end?: boolean };
      try { event = JSON.parse(message.data); } catch { return; }
      if (event.lines) lines.push(...event.lines);
      if (event.end) finish();
    };
    source.onerror = () => { if (source.readyState === EventSource.CLOSED) finish(lines.length ? undefined : new Error("unreadable")); };
  });
}

const podColors = ["text-[#79c0ff]", "text-[#d2a8ff]", "text-[#7ee787]", "text-[#ffa657]", "text-[#ff7b72]", "text-[#f2cc60]", "text-[#a5d6ff]", "text-[#56d4dd]"];
export const MERGED_POD_LIMIT = 8;

/** The recent log of a workload's pods merged by time, with a search across all of them. */
export function K8sMergedLogs({ cluster, namespace, pods, containers }: { cluster: K8sCluster; namespace: string; pods: string[]; containers: string[] }) {
  const [container, setContainer] = useState(containers[0] || "");
  const [tail, setTail] = useState("200");
  const [filter, setFilter] = useState("");
  const [auto, setAuto] = useState(false);
  const [round, setRound] = useState(0);
  const [lines, setLines] = useState<MergedLine[]>([]);
  const [failed, setFailed] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const shownPods = pods.slice(0, MERGED_POD_LIMIT);
  const podKey = shownPods.join(",");
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    void (async () => {
      const results: Array<[string, string[]]> = [];
      const missing: string[] = [];
      // One pod at a time: the browser allows few open connections per site.
      for (const pod of podKey.split(",").filter(Boolean)) {
        try {
          results.push([pod, await readPodLog(cluster.id, { namespace, pod, container, tail }, controller.signal)]);
        } catch {
          if (controller.signal.aborted) return;
          missing.push(pod);
        }
      }
      if (controller.signal.aborted) return;
      setLines(mergePodLogs(results));
      setFailed(missing);
      setLoading(false);
    })();
    return () => controller.abort();
  }, [cluster.id, namespace, podKey, container, tail, round]);
  useEffect(() => {
    if (!auto || loading) return;
    const timer = window.setTimeout(() => setRound((value) => value + 1), 15_000);
    return () => window.clearTimeout(timer);
  }, [auto, loading]);
  const shown = useMemo(() => {
    const text = filter.trim().toLowerCase();
    return text ? lines.filter((line) => `${line.pod} ${line.text}`.toLowerCase().includes(text)) : lines;
  }, [lines, filter]);
  const color = (pod: string) => podColors[Math.max(0, shownPods.indexOf(pod)) % podColors.length];
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        {containers.length > 1 && (
          <Select className={`w-auto ${control}`} value={container} onChange={(event) => setContainer(event.target.value)} aria-label={localize("容器", "Container")}>
            {containers.map((name) => <option key={name} value={name}>{name}</option>)}
          </Select>
        )}
        <Select className={`w-auto ${control}`} value={tail} onChange={(event) => setTail(event.target.value)} aria-label={localize("行数", "Lines")}>
          {["100", "200", "1000"].map((value) => <option key={value} value={value}>{localize("每个 Pod 最近 {n} 行", "last {n} per pod", { n: value })}</option>)}
        </Select>
        <label className="flex items-center gap-1"><Checkbox checked={auto} onChange={(event) => setAuto(event.target.checked)} />{localize("每 15 秒刷新", "Refresh every 15 s")}</label>
        <Input className={cn(control, "min-w-[8rem] flex-1")} value={filter} onChange={(event) => setFilter(event.target.value)} placeholder={localize("在所有 Pod 里搜索", "Search all pods")} />
        <Button size="sm" variant="ghost" disabled={loading} onClick={() => setRound((value) => value + 1)}>{localize("刷新", "Refresh")}</Button>
      </div>
      <VirtualList
        items={shown}
        itemHeight={20}
        className="h-[55vh] overflow-auto rounded-lg bg-code p-3 font-mono text-micro leading-5 text-code-foreground"
        renderItem={(line, index) => (
          <div key={index} className="whitespace-pre-wrap break-all">
            <span className={cn("mr-2", color(line.pod))}>{line.pod}</span>
            {line.time ? <span className="mr-2 text-code-muted">{line.time.replace("T", " ").replace(/\.\d+/, "").replace("Z", "")}</span> : null}
            {line.text || " "}
          </div>
        )}
        footer={
          <>
            {loading && <p className="text-code-muted">{localize("正在读取各 Pod 的日志…", "Reading each pod's log…")}</p>}
            {!loading && !shown.length && <p className="text-code-muted">{filter ? localize("没有匹配的行", "No matching lines") : localize("没有日志", "No log lines")}</p>}
          </>
        }
      />
      <p className="text-xs text-muted-foreground">
        {localize("按时间合并了 {n} 个 Pod 的日志。", "Merged by time from {n} pods.", { n: shownPods.length - failed.length })}
        {pods.length > MERGED_POD_LIMIT ? localize(" 只读取前 {n} 个 Pod。", " Only the first {n} pods are read.", { n: MERGED_POD_LIMIT }) : ""}
        {failed.length ? localize(" 读不到：{list}。", " Could not read: {list}.", { list: failed.join(listSep()) }) : ""}
      </p>
    </div>
  );
}
