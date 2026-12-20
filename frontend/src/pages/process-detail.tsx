import { LoadingState } from "@/components/ui/states";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { ErrorNotice } from "@/components/error-notice";
import { useMemo, useState } from "react";
import { ChevronDown, ChevronRight, ShieldPlus } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { useV8Query } from "@/hooks/use-v8-query";
import { formatBytes } from "@/lib/formatters";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { NewServiceDialog } from "./services-unit";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/process-detail";
import "@/i18n/pages/windows-workbench";

/* One process in depth, its resource history, the process tree, and
   turning a process into a systemd service. */

export type TreeProcess = { pid: number; ppid: number; user: string; cpu: number; memory: number; name: string; command: string };
type Socket = { protocol?: string; local: string; peer?: string };
type Detail = { pid: number; ppid: number; name: string; state: string; user: string; threads: number; rssKb: number; command: string; exe: string; cwd: string; started: string; unit?: string; env: Record<string, string>; listening: Socket[]; connections: Socket[]; files: string[]; fileCount: number; children: TreeProcess[] };
type Point = { at: number; cpu: number; memory: number; count: number };

/** Parents with their children, depth-first, CPU-heaviest first among siblings. */
export function flattenTree(items: TreeProcess[], collapsed: Set<number>, query = "") {
  const byParent = new Map<number, TreeProcess[]>();
  const pids = new Set(items.map((item) => item.pid));
  for (const item of items) {
    const parent = pids.has(item.ppid) && item.ppid !== item.pid ? item.ppid : 0;
    byParent.set(parent, [...(byParent.get(parent) || []), item]);
  }
  for (const list of byParent.values()) list.sort((a, b) => b.cpu - a.cpu || a.pid - b.pid);
  // A search keeps matching processes and their ancestors.
  const needle = query.trim().toLowerCase();
  const keep = new Set<number>();
  if (needle) {
    const parentOf = new Map(items.map((item) => [item.pid, item.ppid]));
    for (const item of items) {
      if (`${item.pid} ${item.name} ${item.command} ${item.user}`.toLowerCase().includes(needle)) {
        for (let pid: number | undefined = item.pid; pid && !keep.has(pid); pid = parentOf.get(pid)) keep.add(pid);
      }
    }
  }
  const rows: Array<TreeProcess & { depth: number; children: number }> = [];
  const walk = (parent: number, depth: number) => {
    for (const item of byParent.get(parent) || []) {
      if (needle && !keep.has(item.pid)) continue;
      const children = (byParent.get(item.pid) || []).length;
      rows.push({ ...item, depth, children });
      if (!collapsed.has(item.pid) || needle) walk(item.pid, depth + 1);
    }
  };
  walk(0, 0);
  return rows;
}

export function ProcessTree({ hostId, onOpen }: { hostId: string; onOpen: (pid: number) => void }) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [collapsed, setCollapsed] = useState<Set<number>>(new Set());
  const tree = useV8Query((signal) => v8Api.call<{ processes: TreeProcess[] }>("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/processes/tree`, undefined, { signal }).then((response) => response.processes || []), [hostId], { passSignal: true, timeoutMs: 40000, dedupKey: `process-tree-${hostId}` });
  const rows = useMemo(() => flattenTree(tree.data || [], collapsed, query), [tree.data, collapsed, query]);
  if (tree.error && !tree.data) return <ErrorNotice error={tree.error} onRetry={tree.reload} compact />;
  if (!tree.data) return <LoadingState className="py-8" />;
  const toggle = (pid: number) => setCollapsed((current) => { const next = new Set(current); if (next.has(pid)) next.delete(pid); else next.add(pid); return next; });
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap gap-2">
        <Input className="h-9 w-64 rounded-md border bg-background px-3 text-sm" value={query} placeholder={t("processDetail.searchKeepsTheParents")} onChange={(event) => setQuery(event.target.value)} />
        <Button size="sm" variant="outline" onClick={() => setCollapsed(new Set((tree.data || []).map((item) => item.pid)))}>{t("processDetail.collapseAll")}</Button>
        <Button size="sm" variant="outline" onClick={() => setCollapsed(new Set())}>{t("processDetail.expandAll")}</Button>
        <Button size="sm" variant="outline" onClick={tree.reload}>{t("common.refresh")}</Button>
      </div>
      <div className="max-h-[65vh] overflow-auto rounded-lg border font-mono text-xs">
        {rows.map((row) => (
          <div key={row.pid} className="flex items-center gap-2 border-b px-2 py-1 hover:bg-muted/40">
            <span style={{ paddingLeft: row.depth * 14 }} className="flex min-w-0 flex-1 items-center gap-1">
              {row.children ? <PlainButton type="button" aria-label={collapsed.has(row.pid) ? t("processDetail.expand") : t("processDetail.collapse")} onClick={() => toggle(row.pid)} className="text-muted-foreground">{collapsed.has(row.pid) && !query ? <ChevronRight className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}</PlainButton> : <span className="w-3.5" />}
              <PlainButton type="button" className="truncate text-left hover:text-primary" title={row.command} onClick={() => onOpen(row.pid)}><span className="font-semibold">{row.name}</span> <span className="text-muted-foreground">{row.pid}</span>{row.children ? <span className="text-muted-foreground"> ({row.children})</span> : null}</PlainButton>
            </span>
            <span className="w-20 truncate text-muted-foreground">{row.user}</span>
            <span className={cn("w-14 text-right", row.cpu >= 50 && "text-destructive")}>{row.cpu.toFixed(1)}%</span>
            <span className="w-14 text-right">{row.memory.toFixed(1)}%</span>
          </div>
        ))}
      </div>
    </div>
  );
}

/** A small CPU and memory chart; gaps are moments it was not among the busiest. */
export function TrendChart({ points }: { points: Point[] }) {
  const { t } = useI18n();
  if (points.length < 2) return <p className="text-xs text-muted-foreground">{t("processDetail.itWasNotAmong")}</p>;
  const width = 600;
  const height = 120;
  const first = points[0].at;
  const span = Math.max(1, points[points.length - 1].at - first);
  const top = Math.max(10, ...points.map((point) => Math.max(point.cpu, point.memory)));
  const line = (pick: (point: Point) => number) => {
    let path = "";
    points.forEach((point, index) => {
      const x = ((point.at - first) / span) * width;
      const y = height - (pick(point) / top) * height;
      const gap = index > 0 && point.at - points[index - 1].at > 300;
      path += `${index === 0 || gap ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)} `;
    });
    return path;
  };
  return (
    <div className="space-y-1">
      <svg viewBox={`0 0 ${width} ${height}`} className="h-32 w-full rounded-md border bg-muted/20" preserveAspectRatio="none" role="img" aria-label={t("processDetail.cpuAndMemoryChart")}>
        <path d={line((point) => point.cpu)} fill="none" stroke="hsl(var(--primary))" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
        <path d={line((point) => point.memory)} fill="none" stroke="hsl(var(--warning))" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
      </svg>
      <p className="flex gap-4 text-xs text-muted-foreground"><span><span className="mr-1 inline-block h-2 w-3 rounded-sm bg-primary" />CPU {t("processDetail.peak")} {Math.max(...points.map((point) => point.cpu)).toFixed(1)}%</span><span><span className="mr-1 inline-block h-2 w-3 rounded-sm bg-warning" />{t("processDetail.memory")} {t("processDetail.peak")} {Math.max(...points.map((point) => point.memory)).toFixed(1)}%</span><span>{t("processDetail.scale", { n: Math.round(top) })}</span></p>
    </div>
  );
}

export function ProcessDetailDialog({ hostId, pid, windowsHost = false, onClose, onOpen }: { hostId: string; pid: number; windowsHost?: boolean; onClose: () => void; onOpen: (pid: number) => void }) {
  const { t } = useI18n();
  const [tab, setTab] = useState<"overview" | "network" | "files" | "env" | "history">("overview");
  const [daemon, setDaemon] = useState(false);
  const detail = useV8Query((signal) => v8Api.call<{ process: Detail }>("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/processes/${pid}`, undefined, { signal }).then((response) => response.process), [hostId, pid], { passSignal: true, timeoutMs: 40000, dedupKey: `process-${hostId}-${pid}` });
  const data = detail.data;
  const isWin = windowsHost || /^[A-Za-z]:\\/.test(data?.exe || "");
  const now = Math.floor(Date.now() / 60000) * 60;
  const trend = useV8Query((signal) => data?.name ? v8Api.call<{ points: Point[] }>("GET", `/api/v8/monitoring/top?hostId=${encodeURIComponent(hostId)}&kind=process&name=${encodeURIComponent(data.name)}&from=${now - 86400}&to=${now}`, undefined, { signal }).then((response) => response.points || []) : Promise.resolve([] as Point[]), [hostId, data?.name, tab === "history"], { passSignal: true, enabled: tab === "history" && Boolean(data?.name), timeoutMs: 20000, dedupKey: `process-trend-${hostId}-${data?.name}` });
  const tabs: Array<[typeof tab, string]> = isWin
    ? [["overview", t("processDetail.overview")], ["network", t("processDetail.portsAndConnections", { n: (data?.listening.length || 0) + (data?.connections.length || 0) })], ["history", t("processDetail.history")]]
    : [["overview", t("processDetail.overview")], ["network", t("processDetail.portsAndConnections", { n: (data?.listening.length || 0) + (data?.connections.length || 0) })], ["files", t("processDetail.openFiles", { n: data?.fileCount || 0 })], ["env", t("processDetail.environment")], ["history", t("processDetail.history")]];
  const facts: Array<[string, string]> = data ? [[t("processDetail.commandLine"), data.command], [t("processDetail.executable"), data.exe], [t("processDetail.workingDirectory"), data.cwd], [t("processDetail.user"), data.user], [t("processDetail.state"), data.state], [t("processDetail.started"), data.started], [t("processDetail.memoryRss"), formatBytes(data.rssKb * 1024)], [t("processDetail.threads"), String(data.threads)], [t("processDetail.parent"), String(data.ppid)], [isWin ? t("winWb.procWinService") : t("processDetail.systemdUnit"), data.unit || t("processDetail.none")]] : [];
  return (
    <>
      <Dialog open onOpenChange={(open) => !open && onClose()}>
        <DialogContent className="max-w-3xl grid-cols-[minmax(0,1fr)] overflow-y-auto">
          <DialogHeader>
            <DialogTitle className="flex flex-wrap items-center gap-2">{data?.name || t("processDetail.process")} <span className="font-mono text-sm text-muted-foreground">PID {pid}</span>{data?.unit && <Badge variant="secondary">{data.unit}</Badge>}</DialogTitle>
            <DialogDescription className="break-all font-mono text-xs">{data?.command || " "}</DialogDescription>
          </DialogHeader>
          {detail.error && !data ? <ErrorNotice error={detail.error} onRetry={detail.reload} compact /> : !data ? <LoadingState className="py-8" /> : (
            <div className="space-y-3">
              <TabBar className="flex-wrap">
                {tabs.map(([value, label]) => <TabBarItem key={value} active={tab === value} onClick={() => setTab(value)}>{label}</TabBarItem>)}
              </TabBar>
              {tab === "overview" && (
                <div className="space-y-3">
                  <dl className="grid gap-x-4 gap-y-2 text-sm sm:grid-cols-[10rem_minmax(0,1fr)]">
                    {facts.map(([label, value]) => <div key={label} className="contents"><dt className="text-muted-foreground">{label}</dt><dd className="break-all font-mono text-xs">{value || "—"}</dd></div>)}
                  </dl>
                  {data.children.length > 0 && <div><p className="text-xs text-muted-foreground">{t("processDetail.children")}</p><div className="mt-1 flex flex-wrap gap-1">{data.children.map((child) => <PlainButton key={child.pid} type="button" onClick={() => onOpen(child.pid)} className="rounded-md border px-2 py-0.5 font-mono text-xs hover:border-primary">{child.name} {child.pid}</PlainButton>)}</div></div>}
                  {!isWin && !data.unit && <div className="flex flex-wrap items-center gap-2 rounded-lg border border-dashed p-2 text-sm"><span className="text-muted-foreground">{t("processDetail.systemdDoesNotManage")}</span><Button size="sm" onClick={() => setDaemon(true)}><ShieldPlus className="h-4 w-4" />{t("processDetail.makeItAService")}</Button></div>}
                </div>
              )}
              {tab === "network" && (
                <div className="space-y-3 text-sm">
                  <div><p className="text-xs text-muted-foreground">{t("processDetail.listening")}</p>{data.listening.length ? <div className="mt-1 flex flex-wrap gap-1">{data.listening.map((item) => <Badge key={`${item.protocol}-${item.local}`} variant="outline" className="font-mono">{item.protocol} {item.local}</Badge>)}</div> : <p className="text-muted-foreground">—</p>}</div>
                  <div><p className="text-xs text-muted-foreground">{t("processDetail.establishedConnectionsUpTo")}</p>{data.connections.length ? <div className="mt-1 max-h-64 overflow-auto rounded-md border font-mono text-xs">{data.connections.map((item, index) => <p key={index} className="border-b px-2 py-0.5">{item.local} → {item.peer}</p>)}</div> : <p className="text-muted-foreground">—</p>}</div>
                </div>
              )}
              {tab === "files" && <div className="max-h-80 overflow-auto rounded-md border font-mono text-xs">{data.files.map((file, index) => <p key={index} className="border-b px-2 py-0.5">{file}</p>)}{data.fileCount > data.files.length && <p className="px-2 py-1 text-muted-foreground">{t("processDetail.inAllFirstShown", { n: data.fileCount, m: data.files.length })}</p>}</div>}
              {tab === "env" && <div className="max-h-80 overflow-auto rounded-md border font-mono text-xs">{Object.keys(data.env).sort().map((key) => <p key={key} className="break-all border-b px-2 py-0.5"><span className="text-primary">{key}</span>={data.env[key]}</p>)}{!Object.keys(data.env).length && <p className="p-2 text-muted-foreground">{t("processDetail.noEnvironmentCouldBe")}</p>}<p className="px-2 py-1 text-muted-foreground">{t("processDetail.valuesWhoseNamesLook")}</p></div>}
              {tab === "history" && (trend.data ? <TrendChart points={trend.data} /> : trend.error ? <ErrorNotice error={trend.error} onRetry={trend.reload} compact /> : <LoadingState className="py-6" />)}
            </div>
          )}
        </DialogContent>
      </Dialog>
      {daemon && data && <NewServiceDialog hostId={hostId} onClose={() => setDaemon(false)} onSaved={() => undefined} initial={{ name: data.name.replace(/[^A-Za-z0-9@._:-]/g, "-"), command: data.exe && data.command.startsWith(data.exe) ? data.command : data.command, directory: data.cwd === "/" ? "" : data.cwd, user: data.user === "root" ? "" : data.user, description: data.name }} />}
    </>
  );
}
