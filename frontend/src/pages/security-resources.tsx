import { uiLocale } from "@/lib/formatters";
import { useEffect, useState } from "react";
import { Loader2, Pause, Play } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";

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
  const { tx, t } = useI18n();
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
  if (!hostId) return <p className="text-sm text-muted-foreground">{tx("请选择一台主机。", "Choose a host.")}</p>;
  const memUsed = data ? data.memTotalKb - data.memAvailableKb : 0;
  const memPercent = data && data.memTotalKb ? 100 * memUsed / data.memTotalKb : 0;
  const head = "px-2 py-1.5 text-left text-xs font-normal text-muted-foreground";
  const cell = "px-2 py-1.5";
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <span>{tx("每 5 秒采样一次（每次取 1 秒内的变化）", "Sampled every 5 seconds (changes over 1 second)")}</span>
        {data ? <span>· {new Date(data.sampledAt).toLocaleTimeString(uiLocale())}</span> : null}
        {loading ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : null}
        <Button size="sm" variant="outline" className="ml-auto" onClick={() => setPaused((value) => !value)}>{paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}{paused ? tx("继续", "Resume") : tx("暂停", "Pause")}</Button>
      </div>
      {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      {!data ? (error ? null : <Loader2 className="mx-auto my-10 h-5 w-5 animate-spin" />) : <>
        {data.hints.length ? <div className="space-y-1 rounded-lg border border-warning/40 bg-warning/5 p-3 text-sm">{data.hints.map((hint) => <p key={hint}>{hint}</p>)}</div> : null}
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
          <Card><CardContent className="space-y-2 pt-5"><div className="flex justify-between text-sm"><span>CPU</span><span className="font-medium">{data.cpu}%</span></div><Bar value={data.cpu} /><p className="text-xs text-muted-foreground">{tx("IO 等待", "IO wait")} {data.iowait}% · {tx("负载", "Load")} {data.load.join(" / ")} · {data.cores.length} {tx("核", "cores")}</p></CardContent></Card>
          <Card><CardContent className="space-y-2 pt-5"><div className="flex justify-between text-sm"><span>{tx("内存", "Memory")}</span><span className="font-medium">{memPercent.toFixed(0)}%</span></div><Bar value={memPercent} /><p className="text-xs text-muted-foreground">{mb(memUsed)} / {mb(data.memTotalKb)} · {tx("缓存", "Cache")} {mb(data.cacheKb)}{data.swapTotalKb ? ` · Swap ${mb(data.swapUsedKb)}/${mb(data.swapTotalKb)}` : ""}</p></CardContent></Card>
          <Card><CardContent className="space-y-1 pt-5 text-sm">{data.disks.map((disk) => <div key={disk.device}><div className="flex justify-between"><span>{disk.device}</span><span className="text-xs text-muted-foreground">↓{rate(disk.readKBps)} ↑{rate(disk.writeKBps)}</span></div><Bar value={disk.utilPercent} /></div>)}{!data.disks.length ? <span className="text-xs text-muted-foreground">{tx("无磁盘数据", "No disks")}</span> : null}</CardContent></Card>
          <Card><CardContent className="space-y-1 pt-5 text-sm">{data.networks.slice(0, 4).map((net) => <div key={net.interface} className="flex justify-between"><span>{net.interface}</span><span className="text-xs text-muted-foreground">↓{rate(net.rxKBps)} ↑{rate(net.txKBps)}</span></div>)}<p className="text-xs text-muted-foreground">{tx("进程 {n} 个", "{n} processes", { n: data.processes })}</p></CardContent></Card>
        </div>
        {data.cores.length > 1 ? <div className="grid grid-cols-4 gap-2 sm:grid-cols-8 lg:grid-cols-12">{data.cores.map((core) => <div key={core.name} title={`${core.name} ${core.percent}%`}><Bar value={core.percent} /><span className="text-[10px] text-muted-foreground">{core.name.replace("cpu", "#")} {core.percent.toFixed(0)}%</span></div>)}</div> : null}
        <div className="grid gap-4 xl:grid-cols-2">
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{tx("CPU 占用最高的进程", "Top processes by CPU")}</CardTitle><CardDescription>{tx("1 秒内的实际占用，100% = 一个核满载", "Actual use over 1 second; 100% = one full core")}</CardDescription></CardHeader>
            <CardContent className="overflow-x-auto"><table className="w-full text-sm"><thead><tr><th className={head}>PID</th><th className={head}>{tx("进程", "Process")}</th><th className={head}>{tx("用户", "User")}</th><th className={head}>CPU</th><th className={head}>{tx("内存", "Memory")}</th></tr></thead><tbody>{data.topCpu.map((item) => <tr key={item.pid} className="border-t"><td className={cell + " font-mono text-xs"}>{item.pid}</td><td className={cell}><span title={item.command}>{item.name}</span></td><td className={cell + " text-xs"}>{item.user}</td><td className={cell}>{item.cpu}%</td><td className={cell + " text-xs"}>{mb(item.rssKb)}</td></tr>)}</tbody></table>{!data.topCpu.length ? <p className="text-xs text-muted-foreground">{tx("采样期间没有进程占用 CPU。", "No process used CPU during the sample.")}</p> : null}</CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{tx("内存占用最高的进程", "Top processes by memory")}</CardTitle></CardHeader>
            <CardContent className="overflow-x-auto"><table className="w-full text-sm"><thead><tr><th className={head}>PID</th><th className={head}>{tx("进程", "Process")}</th><th className={head}>{tx("用户", "User")}</th><th className={head}>{tx("常驻内存", "RSS")}</th></tr></thead><tbody>{data.topMemory.map((item) => <tr key={item.pid} className="border-t"><td className={cell + " font-mono text-xs"}>{item.pid}</td><td className={cell}>{item.name}</td><td className={cell + " text-xs"}>{item.user}</td><td className={cell}>{mb(item.rssKb)}</td></tr>)}</tbody></table></CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{tx("网络连接", "Connections")}</CardTitle></CardHeader>
            <CardContent className="space-y-3 text-sm">
              <div className="flex flex-wrap gap-1.5">{Object.entries(data.tcpStates).sort((a, b) => b[1] - a[1]).map(([state, count]) => <Badge key={state} variant={state === "SYN-RECV" && count > 200 ? "danger" : "outline"}>{state} {count}</Badge>)}</div>
              {data.topPeers.length ? <table className="w-full"><thead><tr><th className={head}>{tx("对端地址（已建立连接）", "Peer (established)")}</th><th className={head}>{tx("连接数", "Connections")}</th></tr></thead><tbody>{data.topPeers.map((peer) => <tr key={peer.ip} className="border-t"><td className={cell + " font-mono text-xs"}>{peer.ip}</td><td className={cell}>{peer.connections}</td></tr>)}</tbody></table> : null}
            </CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{tx("磁盘空间", "File systems")}</CardTitle></CardHeader>
            <CardContent className="space-y-2 text-sm">{data.fileSystems.map((fs) => <div key={fs.mount}><div className="flex justify-between"><span className="font-mono text-xs">{fs.mount}</span><span className="text-xs text-muted-foreground">{mb(fs.usedKb)} / {mb(fs.sizeKb)} · inode {fs.inodePercent}%</span></div><Bar value={fs.usedPercent} /></div>)}</CardContent>
          </Card>
        </div>
      </>}
    </div>
  );
}
