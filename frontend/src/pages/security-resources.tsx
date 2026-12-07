import { LoadingState } from "@/components/ui/states";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { uiLocale } from "@/lib/formatters";
import { useEffect, useState } from "react";
import { Loader2, Pause, Play } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import "@/i18n/pages/security-resources";

interface ProcessUsage { pid: string; user: string; name: string; command?: string; cpu: number; rssKb: number }
interface Resources {
  sampledAt: string; cpu: number; iowait: number; cores: Array<{ name: string; percent: number }>; load: number[]; uptimeSeconds: number; processes: number;
  memTotalKb: number; memAvailableKb: number; cacheKb: number; swapTotalKb: number; swapUsedKb: number;
  disks: Array<{ device: string; readKBps: number; writeKBps: number; readIops: number; writeIops: number; utilPercent: number }>;
  networks: Array<{ interface: string; rxKBps: number; txKBps: number; rxTotalMB: number; txTotalMB: number }>;
  topCpu: ProcessUsage[]; topMemory: ProcessUsage[]; tcpStates: Record<string, number>; topPeers: Array<{ ip: string; connections: number }>;
  fileSystems: Array<{ mount: string; sizeKb: number; usedKb: number; usedPercent: number; inodePercent: number }>;
  hints: string[];
}

const mb = (kb: number) => kb >= 1048576 ? `${(kb / 1048576).toFixed(1)} GB` : `${(kb / 1024).toFixed(0)} MB`;
const rate = (kb: number) => kb >= 1024 ? `${(kb / 1024).toFixed(1)} MB/s` : `${kb.toFixed(1)} KB/s`;

function Bar({ value, warn = 80, danger = 90 }: { value: number; warn?: number; danger?: number }) {
  const color = value >= danger ? "bg-destructive" : value >= warn ? "bg-warning" : "bg-primary";
  return <div className="h-1.5 w-full rounded-full bg-muted"><div className={`h-1.5 rounded-full ${color}`} style={{ width: `${Math.min(100, Math.max(0, value))}%` }} /></div>;
}

/** Live resource monitor: one-second samples refreshed every 5 seconds. */
export function ResourceMonitor({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const [data, setData] = useState<Resources | null>(null);
  const [error, setError] = useState("");
  const [paused, setPaused] = useState(false);
  const [loading, setLoading] = useState(false);
  useEffect(() => {
    if (!hostId || paused) return;
    let cancelled = false;
    let timer = 0;
    const load = async () => {
      setLoading(true);
      try {
        const response = await v8Api.getSecurityResources(hostId) as unknown as { success?: boolean; message?: string; resources?: Resources };
        if (response.success === false) throw new Error(response.message || "request failed");
        if (!cancelled) { setData(response.resources || null); setError(""); }
      } catch (reason) {
        if (!cancelled) setError(errorMessage(reason, t));
      } finally {
        if (!cancelled) { setLoading(false); timer = window.setTimeout(() => void load(), 5000); }
      }
    };
    void load();
    return () => { cancelled = true; window.clearTimeout(timer); };
  }, [hostId, paused, t]);
  if (!hostId) return <p className="text-sm text-muted-foreground">{t("securityResources.chooseAHost")}</p>;
  const memUsed = data ? data.memTotalKb - data.memAvailableKb : 0;
  const memPercent = data && data.memTotalKb ? 100 * memUsed / data.memTotalKb : 0;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <span>{t("securityResources.sampledEvery5Seconds")}</span>
        {data ? <span>· {new Date(data.sampledAt).toLocaleTimeString(uiLocale())}</span> : null}
        {loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
        <Button size="sm" variant="outline" className="ml-auto" onClick={() => setPaused((value) => !value)}>{paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}{paused ? t("securityResources.resume") : t("securityResources.pause")}</Button>
      </div>
      {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      {!data ? (error ? null : <LoadingState />) : <>
        {data.hints.length ? <div className="space-y-1 rounded-lg border border-warning/40 bg-warning/5 p-3 text-sm">{data.hints.map((hint) => <p key={hint}>{hint}</p>)}</div> : null}
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
          <Card><CardContent className="space-y-2 pt-5"><div className="flex justify-between text-sm"><span>CPU</span><span className="font-medium">{data.cpu}%</span></div><Bar value={data.cpu} /><p className="text-xs text-muted-foreground">{t("securityResources.ioWait")} {data.iowait}% · {t("securityResources.load")} {data.load.join(" / ")} · {data.cores.length} {t("securityResources.cores")}</p></CardContent></Card>
          <Card><CardContent className="space-y-2 pt-5"><div className="flex justify-between text-sm"><span>{t("securityResources.memory")}</span><span className="font-medium">{memPercent.toFixed(0)}%</span></div><Bar value={memPercent} /><p className="text-xs text-muted-foreground">{mb(memUsed)} / {mb(data.memTotalKb)} · {t("securityResources.cache")} {mb(data.cacheKb)}{data.swapTotalKb ? ` · Swap ${mb(data.swapUsedKb)}/${mb(data.swapTotalKb)}` : ""}</p></CardContent></Card>
          <Card><CardContent className="space-y-1 pt-5 text-sm">{data.disks.map((disk) => <div key={disk.device}><div className="flex justify-between"><span>{disk.device}</span><span className="text-xs text-muted-foreground">↓{rate(disk.readKBps)} ↑{rate(disk.writeKBps)}</span></div><Bar value={disk.utilPercent} /></div>)}{!data.disks.length ? <span className="text-xs text-muted-foreground">{t("securityResources.noDisks")}</span> : null}</CardContent></Card>
          <Card><CardContent className="space-y-1 pt-5 text-sm">{data.networks.slice(0, 4).map((net) => <div key={net.interface} className="flex justify-between"><span>{net.interface}</span><span className="text-xs text-muted-foreground">↓{rate(net.rxKBps)} ↑{rate(net.txKBps)}</span></div>)}<p className="text-xs text-muted-foreground">{t("securityResources.processes", { n: data.processes })}</p></CardContent></Card>
        </div>
        {data.cores.length > 1 ? <div className="grid grid-cols-4 gap-2 sm:grid-cols-8 lg:grid-cols-12">{data.cores.map((core) => <div key={core.name} title={`${core.name} ${core.percent}%`}><Bar value={core.percent} /><span className="text-micro text-muted-foreground">{core.name.replace("cpu", "#")} {core.percent.toFixed(0)}%</span></div>)}</div> : null}
        <div className="grid gap-4 xl:grid-cols-2">
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityResources.topProcessesByCpu")}</CardTitle><CardDescription>{t("securityResources.actualUseOver1")}</CardDescription></CardHeader>
            <CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>PID</TableHead><TableHead>{t("securityResources.process")}</TableHead><TableHead>{t("securityResources.user")}</TableHead><TableHead>CPU</TableHead><TableHead>{t("securityResources.memory")}</TableHead></TableRow></TableHeader><TableBody>{data.topCpu.map((item) => <TableRow key={item.pid}><TableCell className="font-mono text-xs">{item.pid}</TableCell><TableCell><span title={item.command}>{item.name}</span></TableCell><TableCell className="text-xs">{item.user}</TableCell><TableCell>{item.cpu}%</TableCell><TableCell className="text-xs">{mb(item.rssKb)}</TableCell></TableRow>)}</TableBody></Table>{!data.topCpu.length ? <p className="text-xs text-muted-foreground">{t("securityResources.noProcessUsedCpu")}</p> : null}</CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityResources.topProcessesByMemory")}</CardTitle></CardHeader>
            <CardContent className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>PID</TableHead><TableHead>{t("securityResources.process")}</TableHead><TableHead>{t("securityResources.user")}</TableHead><TableHead>{t("securityResources.rss")}</TableHead></TableRow></TableHeader><TableBody>{data.topMemory.map((item) => <TableRow key={item.pid}><TableCell className="font-mono text-xs">{item.pid}</TableCell><TableCell>{item.name}</TableCell><TableCell className="text-xs">{item.user}</TableCell><TableCell>{mb(item.rssKb)}</TableCell></TableRow>)}</TableBody></Table></CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityResources.connections")}</CardTitle></CardHeader>
            <CardContent className="space-y-3 text-sm">
              <div className="flex flex-wrap gap-1.5">{Object.entries(data.tcpStates).sort((a, b) => b[1] - a[1]).map(([state, count]) => <Badge key={state} variant={state === "SYN-RECV" && count > 200 ? "danger" : "outline"}>{state} {count}</Badge>)}</div>
              {data.topPeers.length ? <Table><TableHeader><TableRow><TableHead>{t("securityResources.peerEstablished")}</TableHead><TableHead>{t("securityResources.connections2")}</TableHead></TableRow></TableHeader><TableBody>{data.topPeers.map((peer) => <TableRow key={peer.ip}><TableCell className="font-mono text-xs">{peer.ip}</TableCell><TableCell>{peer.connections}</TableCell></TableRow>)}</TableBody></Table> : null}
            </CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{t("securityResources.fileSystems")}</CardTitle></CardHeader>
            <CardContent className="space-y-2 text-sm">{data.fileSystems.map((fs) => <div key={fs.mount}><div className="flex justify-between"><span className="font-mono text-xs">{fs.mount}</span><span className="text-xs text-muted-foreground">{mb(fs.usedKb)} / {mb(fs.sizeKb)} · inode {fs.inodePercent}%</span></div><Bar value={fs.usedPercent} /></div>)}</CardContent>
          </Card>
        </div>
      </>}
    </div>
  );
}
